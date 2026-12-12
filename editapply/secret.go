package editapply

import (
	"path/filepath"
	"strings"
)

// SecretFileGlobs match basenames (via filepath.Match, against the lowercased
// basename — see MatchesSecretName) that must never be read into the index or
// targeted by an edit. All patterns are lowercase so the case-fold match is
// symmetric. The gate is basename-only (no path context is available), so
// patterns that would otherwise rely on a directory (kubeconfig under .kube/,
// service-account JSON under a creds path) are shaped to match on the basename
// alone without over-matching ordinary files.
var SecretFileGlobs = []string{
	".env",
	".env.*",
	// Other env files (2026-11-30 red-team F5): `prod.env`, `app.env` and
	// `.envrc` hold the same kind of secrets as `.env` and were readable because
	// only `.env`/`.env.*` were listed. Conservative on purpose -- config files
	// that merely CONTAIN a secret (docker-compose.yml, database.yml) stay
	// editable and rely on content scrubbing, so the owner can still work on
	// them. `*.env` matches `.env` too (harmless; already listed above).
	"*.env",
	".envrc",
	// Terraform variable files: routinely hold credentials in plaintext, like
	// the *.tfstate sibling already listed below.
	"*.tfvars",
	"*.tfvars.json",
	"*.pem",
	"*.key",
	"id_rsa*",
	"*.p12",

	// SSH private keys other than RSA. Exact names (no trailing "*") so the
	// matching ".pub" PUBLIC keys — which are not secrets — are NOT flagged.
	// (The broader id_rsa* above is a wildcard so it keeps catching private-key
	// copies like id_rsa.old / id_rsa_backup; its id_rsa.pub PUBLIC-key sibling
	// is carved back out via SecretNameAllowlist below, giving it the same
	// .pub precision these exact-match patterns already have.)
	"id_ed25519",
	"id_ecdsa",
	"id_dsa",

	// Credential-bearing dotfiles (auth tokens / passwords in the file itself).
	".npmrc",
	".netrc",
	"_netrc", // Windows/legacy variant of .netrc — same credential contents.
	".pgpass",
	".htpasswd", // Apache HTTP basic-auth file: username:password-hash pairs.

	// Kubernetes configs carry embedded client certs/tokens. Basename-only, so
	// a bare file literally named "config" (the .kube/config case) is NOT
	// caught — matching bare "config" would flag far too many ordinary files.
	// Content scrubbing (Layer 2) is what covers that residual gap.
	"*kubeconfig*",

	// PKCS#12 cert+key bundles (sibling of the existing *.p12).
	"*.pfx",

	// Terraform state — routinely contains secrets in plaintext. The .backup
	// sibling needs its own pattern (*.tfstate does not match the trailing
	// ".backup").
	"*.tfstate",
	"*.tfstate.backup",

	// Cloud service-account key files. Scoped to the "service-account" name so
	// bare *.json (package.json, tsconfig.json, ...) is NOT swept in; the
	// GCP-style *-<hash>.json form is deliberately NOT matched here (too broad
	// for a basename gate) and is left to Layer 2.
	"*service-account*.json",
	"*serviceaccount*.json",

	// Keyrings, keystores, and password databases.
	"*.kdbx",
	"*.keystore",
	"*.jks",
	"*.keychain",
	"*.pkcs12",
}

// SecretSubstrings is a defense-in-depth net beyond the glob list: any
// basename containing one of these (case-insensitive) is refused too.
// Over-refusing is a safe failure mode for a security boundary; under-
// refusing isn't.
var SecretSubstrings = []string{"secret", "credential", "private_key", "privatekey", "id_token"}

// SecretNameAllowlist carves specific PUBLIC-key names back out of the broader
// private-key globs above. The exact-match SSH patterns (id_ed25519, id_ecdsa,
// id_dsa) never match their ".pub" siblings, so they need no carve-out — but
// id_rsa* is intentionally a WILDCARD (to keep catching private-key copies such
// as id_rsa.old and id_rsa_backup), which also swept up id_rsa.pub, a PUBLIC key
// that is not a secret. This restores the same .pub precision the exact-match
// patterns already have, without narrowing id_rsa*'s reach over genuine
// private-key variants. It is applied AFTER the substring net (so a name that
// literally contains "secret"/"credential" still over-refuses) and BEFORE the
// glob list (so it overrides id_rsa*). Excluding a public key opens no writer
// path — it only stops an over-broad refusal on a file that was never a secret.
var SecretNameAllowlist = []string{
	"*.pub",
}

// MatchesSecretName reports whether base (a file's basename) matches the
// indexer's and edit-applier's shared secret-file policy. This is the single
// source of truth for that policy — daemon's chunker.go and this package's
// ResolveSafeTargetPath both call it, rather than each keeping their own copy.
func MatchesSecretName(base string) bool {
	// NormalizeComponent, not strings.ToLower: Win32 strips trailing dots and
	// spaces before resolving, so ".env " and "id_rsa." reach the same files a
	// bare fold would let past. See pathhazard.go.
	lower := NormalizeComponent(base)
	// Public-key carve-outs: names a broader private-key glob or substring would
	// catch but that are not secrets (SSH .pub public keys). Checked before the
	// substrings and globs so wildcards and "secret" substring can stay broad
	// while their .pub siblings are allowed.
	for _, allow := range SecretNameAllowlist {
		if ok, _ := filepath.Match(allow, lower); ok {
			return false
		}
	}

	for _, sub := range SecretSubstrings {
		if strings.Contains(lower, sub) {
			return true
		}
	}

	// Match the globs against the lowercased basename. filepath.Match has no
	// case-fold mode, so matching against the original-case base let case
	// variants (.ENV, *.PEM, *.KEY, *.P12, ID_RSA) slip through. The globs in
	// SecretFileGlobs are all lowercase, so comparing against lower is symmetric.
	for _, glob := range SecretFileGlobs {
		if ok, _ := filepath.Match(glob, lower); ok {
			return true
		}
	}
	return false
}
