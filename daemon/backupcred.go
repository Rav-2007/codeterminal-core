package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"

	"mochiii/protocol"
)

// THE BACKUP KEY (/connect backup; fallback.go has when it is used, and
// docs/PROVIDER_FALLBACK.md the whole design). It is connected the way the key
// in use is -- its shape checked, the provider asked whether it accepts it,
// its models found -- and kept in backup-credentials.json beside
// credentials.json, in the same 0600 form. Three things differ:
//
//   - IT NEVER BECOMES THE KEY IN USE. Nothing here calls setProvider: the
//     backup is asked only when the provider in use cannot answer.
//   - IT MUST BE A DIFFERENT KEY. The key in use again would fail the same way.
//   - IT HAS A MODEL OF ITS OWN. A question the backup answers goes to the
//     model it was connected with, never to the provider in use's model name,
//     which another provider would not know.

// connectBackup answers a ConnectRequest with Backup set: connect, Show or
// Forget, about the backup key.
func (s *Server) connectBackup(ctx context.Context, req protocol.ConnectRequest) protocol.ConnectResponse {
	resp := s.connectBackupResult(ctx, req)
	resp.Backup = true
	return resp
}

func (s *Server) connectBackupResult(ctx context.Context, req protocol.ConnectRequest) protocol.ConnectResponse {
	path, err := backupCredentialsPath()
	if err != nil {
		return protocol.ConnectResponse{Error: err.Error()}
	}
	if os.Getenv("MOCHIII_USE_PROXY") == "true" {
		// Saying so beats storing a key that would never be asked.
		return protocol.ConnectResponse{Error: "Mochiii is running through the managed proxy, which has no backup; nothing was saved"}
	}
	switch {
	case req.Forget:
		removed, err := forgetCredential(path)
		if err != nil {
			return protocol.ConnectResponse{Error: err.Error()}
		}
		s.fallback().remember(storedCredential{})
		s.rebuildCredScrubber()
		detail := "the backup key was removed; when the provider in use cannot answer, a model server on this computer is asked, if one is running"
		if !removed {
			detail = "no backup key was stored, so there was nothing to remove"
		}
		return protocol.ConnectResponse{Ok: true, Outcome: protocol.ConnectRemoved, Detail: detail}

	case req.Show:
		stored, warn, err := loadCredential(path)
		if err != nil {
			return protocol.ConnectResponse{Error: err.Error()}
		}
		detail := "no backup key is stored; when the provider in use cannot answer, a model server on this computer is asked, if one is running"
		switch {
		case stored.keylessLocal():
			detail = "the backup is the model server on this computer at " + stored.APIBase
		case stored.configured() && stored.Verified:
			detail = "a backup key is stored, and the provider accepted it when it was saved"
		case stored.configured():
			detail = "a backup key is stored, and was not verified when it was saved"
		}
		if warn != "" {
			detail += "; " + warn
		}
		return protocol.ConnectResponse{
			Ok: true, Outcome: protocol.ConnectShown, Detail: detail,
			MaskedKey: maskKey(stored.APIKey), APIBase: stored.APIBase,
			Model: backupModel(stored), ModelCount: len(stored.Models),
		}
	}

	key := strings.TrimSpace(req.APIKey)
	if key == "" && isLoopbackBase(req.APIBase) {
		return s.connectBackupLocal(ctx, req.APIBase, path)
	}
	if err := validateKeyShape(key); err != nil {
		return protocol.ConnectResponse{Error: err.Error() + "; nothing was saved"}
	}
	inKey, inBase := s.credentials()
	if key == strings.TrimSpace(inKey) {
		return protocol.ConnectResponse{Error: "that is the key already in use, and a backup has to be a different key " +
			"(another provider's, or another account's); nothing was saved"}
	}

	// WHERE IT GOES: the address named, else the one the key's prefix names. The
	// provider in use is not a fallback guess here: a backup on the same
	// provider is a different account, and the person names it if so.
	stored, _, _ := loadCredential(path)
	target := resolveConnectBase(req.APIBase, key, "", stored, "")
	if len(target.Candidates) > 0 {
		ids := make([]string, 0, len(target.Candidates))
		names := make([]string, 0, len(target.Candidates))
		for _, p := range target.Candidates {
			ids, names = append(ids, p.ID), append(names, p.Name)
		}
		return protocol.ConnectResponse{
			Ok: false, Outcome: protocol.ConnectNeedsProvider, Candidates: ids,
			Detail: "keys that start with \"sk-\" are issued by " + strings.Join(names, ", ") +
				", and nothing in this one says which",
		}
	}
	base := target.Base
	if err := validateConnectBase(base); err != nil {
		return protocol.ConnectResponse{Error: err.Error()}
	}

	setup := providerSetup{Check: verification{Outcome: verifyInconclusive, Detail: "not checked, because the client asked for no verification"}}
	if !req.NoVerify {
		timeout := connectVerifyTimeout
		if !usesRoutingDialect(base) {
			timeout = providerSetupTimeout
		}
		vctx, cancel := context.WithTimeout(ctx, timeout)
		setup = setUpProvider(vctx, http.DefaultClient, base, key, s.logger.Printf)
		cancel()
	}
	result := setup.Check
	if result.Outcome == verifyRejected {
		return protocol.ConnectResponse{
			Ok: false, Outcome: protocol.ConnectRejected, Detail: result.Detail,
			APIBase: base, Notes: appendNote(nil, target.note()),
		}
	}

	model := setup.DefaultModel
	if model == "" && usesRoutingDialect(base) && s.cfg != nil {
		// OpenRouter: models.json's default tier, as the key in use would get.
		model = s.cfg.Tiers[s.cfg.DefaultTier].Slug
	}
	cred := storedCredential{
		APIBase: base, APIKey: key, Verified: result.proven(),
		DefaultModel: model, Models: setup.Models, QuietModels: setup.Quiet,
	}
	if err := saveCredential(path, cred); err != nil {
		return protocol.ConnectResponse{Error: err.Error()}
	}
	s.fallback().remember(cred)
	s.rebuildCredScrubber() // the daemon holds the backup key from now on

	outcome := protocol.ConnectUnverified
	if result.proven() {
		outcome = protocol.ConnectAccepted
	}
	notes := appendNote(nil, target.note())
	if sameAPIBase(base, inBase) {
		notes = append(notes, "the backup is on the same provider as the key in use: it helps when that key's own limit "+
			"is used up, not when the provider itself is down")
	}
	notes = append(notes, fmt.Sprintf("the backup is asked only when %s cannot answer, and each answer it gives says so",
		providerName(inBase)))
	return protocol.ConnectResponse{
		Ok: true, Outcome: outcome, Detail: result.Detail,
		MaskedKey: maskKey(key), APIBase: base,
		Model: model, ModelCount: len(setup.Models), ModelTested: setup.Tested,
		Notes: notes,
	}
}

// connectBackupLocal makes a model server on this computer the backup: asked
// first, before any other server found running.
func (s *Server) connectBackupLocal(ctx context.Context, base, path string) protocol.ConnectResponse {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if err := validateConnectBase(base); err != nil {
		return protocol.ConnectResponse{Error: err.Error()}
	}
	if _, inBase := s.credentials(); sameAPIBase(base, inBase) {
		return protocol.ConnectResponse{Error: "that server is the provider in use, and a backup has to be a different one; nothing was saved"}
	}
	lctx, cancel := context.WithTimeout(ctx, localDiscoverTimeout)
	models, status, _, err := listModels(lctx, localHTTP, base, "")
	cancel()
	switch {
	case err != nil:
		return protocol.ConnectResponse{Error: fmt.Sprintf("nothing answered at %s -- is the model server running? "+
			"(for Ollama: ollama serve); nothing was saved", base)}
	case refusesKey(status, ""):
		return protocol.ConnectResponse{Error: fmt.Sprintf("the server at %s asks for a key (HTTP %d); "+
			"paste it with /connect backup %s; nothing was saved", base, status, base)}
	}
	ids := chatModelIDs(models)
	if len(ids) == 0 {
		return protocol.ConnectResponse{Error: fmt.Sprintf("the server at %s answered (HTTP %d) but lists no models -- "+
			"download one first (for Ollama: ollama pull qwen2.5-coder:7b); nothing was saved", base, status)}
	}
	cred := storedCredential{APIBase: base, Verified: true, DefaultModel: ids[0], Models: ids}
	if err := saveCredential(path, cred); err != nil {
		return protocol.ConnectResponse{Error: err.Error()}
	}
	s.fallback().remember(cred)
	return protocol.ConnectResponse{
		Ok: true, Outcome: protocol.ConnectAccepted,
		Detail:  "the model server on this computer answered; it is the backup, and needs no key",
		APIBase: base, Model: ids[0], ModelCount: len(ids),
	}
}

// backupModel is the model a backup answers with: the one chosen, else the one
// found when it was connected.
func backupModel(c storedCredential) string {
	if c.ChosenModel != "" {
		return c.ChosenModel
	}
	return c.DefaultModel
}
