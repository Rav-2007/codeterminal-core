package main

import (
	"reflect"
	"strings"
	"testing"

	"mochiii/protocol"
)

// fakeSecrets holds one syntactically-valid (but not real) example per
// pattern in scrubPatterns, built to satisfy each regex's length/charset
// requirements exactly. None of these are live credentials.
var fakeSecrets = map[string]string{
	"openai_key":     "sk-" + strings.Repeat("a1B2", 6), // 24 chars, >= 20
	"aws_access_key": "AKIA1234567890ABCDEF",            // AKIA + 16
	"github_token":   "ghp_" + strings.Repeat("x9Y8", 6),
	// A fine-grained GitHub token: github_pat_, 22 characters, '_', 59 more.
	// The shape GitHub recommends -- and the one /github connect is most
	// likely to be handed -- and the pattern above did not know it.
	"github_fine_grained_token": "github_pat_11" + strings.Repeat("AbC9", 5) + "_" + strings.Repeat("xY7_z", 11) + "Q2w4",
	"slack_token":               "xoxb-1234567890-abcdefghijklmno",
	"google_key":                "AIza" + strings.Repeat("q", 35),
	"supabase_secret":           "sb_secret_" + strings.Repeat("z7", 12),
	"supabase_publishable":      "sb_publishable_" + strings.Repeat("z7", 12),
	"mochiii_key":               "mochi_" + strings.Repeat("0a1b2c3d4e", 3), // 30 hex chars
	"stripe_secret_key":         "sk_live_" + strings.Repeat("4aB7", 6),
	"private_key_block":         "-----BEGIN PRIVATE KEY-----\nMIIBVwIBADANBgkqhkiG9w0BAQEFAASCAT\n-----END PRIVATE KEY-----",
	// The providers /connect accepts, in the shape each one really issues.
	"openrouter_key":    "sk-or-v1-" + strings.Repeat("0a1b2c3d", 8), // 64 hex
	"anthropic_key":     "sk-ant-api03-" + strings.Repeat("aB3_dE-5", 10),
	"nvidia_key":        "nvapi-" + strings.Repeat("Zx9K_q2L-", 7),
	"together_key":      "tgp_v1_" + strings.Repeat("aB3dE5-_", 6),
	"xai_key":           "xai-" + strings.Repeat("aB3dE5gH", 10),
	"cerebras_key":      "csk-" + strings.Repeat("a1b2c3d4", 6),
	"groq_key":          "gsk_" + strings.Repeat("aB3dE5gH", 7),
	"huggingface_token": "hf_" + strings.Repeat("aB3dE5gHj", 4),
	"fireworks_key":     "fw_" + strings.Repeat("3ZaB5dE7", 3),
}

// A key the issuer formats with hyphens inside it. The first pattern in the
// table only ever knew "sk-" followed by letters and digits, so these went out
// whole: OpenAI's own current keys, and the key this product has always used.
func TestScrub_KeysWithHyphensInsideThem(t *testing.T) {
	for name, secret := range map[string]string{
		"openai project key":         "sk-proj-" + strings.Repeat("aB3_dE-5gH", 12),
		"openai service account key": "sk-svcacct-" + strings.Repeat("aB3_dE-5gH", 12),
		"openrouter key":             "sk-or-v1-" + strings.Repeat("f0e1d2c3", 8),
	} {
		cleaned, reds := scrub("OPENAI_API_KEY="+secret+"\n", false)
		if strings.Contains(cleaned, secret) || strings.Contains(cleaned, secret[len(secret)-12:]) || len(reds) == 0 {
			t.Errorf("%s left the machine: %q", name, cleaned)
		}
	}
}

// ONE LIST. protocol.Providers() is what /connect recognises a pasted key by;
// a key Mochiii knows well enough to route must be a key it knows well enough
// not to send to somebody else. Adding a provider with a new prefix and no
// pattern here fails this test.
func TestScrub_KnowsEveryConnectableProvidersKey(t *testing.T) {
	checked := 0
	for _, p := range protocol.Providers() {
		for _, prefix := range p.KeyPrefixes {
			checked++
			secret := prefix + strings.Repeat("aB3dE5gH", 6) // 48 key characters
			cleaned, reds := scrub("the "+p.Name+" key is "+secret+" (do not share)", false)
			if strings.Contains(cleaned, secret) || len(reds) == 0 {
				t.Errorf("a %s key (%s...) is not scrubbed: %q", p.Name, prefix, cleaned)
			}
		}
	}
	if checked < 10 {
		t.Fatalf("only %d key prefixes were checked; the provider list did not load", checked)
	}
}

// PRECISION FIRST still holds: none of the new shapes may touch ordinary code
// and prose, and the oldest one no longer reaches into the middle of a word.
func TestScrub_LeavesOrdinaryWordsThatLookLikeKeysAlone(t *testing.T) {
	for _, text := range []string{
		"git checkout task-implementmultiproviderkeys1",
		"see risk-assessmentdocumentversion2 for the details",
		`volume: "disk-0a1b2c3d4e5f6a7b8c9d0e1f"`,
		"deploy/flask-7d9f8c6b5d4c3b2a1f0e9d8c7b6a ready",
		"from huggingface_hub import hf_hub_download_with_retries_and_local_cache",
		"hf_tokenizer_fast = load(hf_model_name_or_path_string_value)",
		"pip install xai-explainability-toolkit-for-python-models",
		"fw_update_checker_for_embedded_devices_v2()",
		"gsk_settings_get_string_value_for_key(settings)",
		"npm i nvapi-client-for-node   # a short package name",
		"csk-rotate is the command; the tgp_v1_ prefix is Together's",
		"sk-ant and sk-or- are prefixes, not keys",
	} {
		if cleaned, reds := scrub(text, false); cleaned != text || len(reds) != 0 {
			t.Errorf("ordinary text was changed:\n  in:  %q\n  out: %q", text, cleaned)
		}
	}
}

func TestScrub_TruePositives(t *testing.T) {
	for kind, secret := range fakeSecrets {
		t.Run(kind, func(t *testing.T) {
			prompt := "here is my key: " + secret + " please use it"
			cleaned, redactions := scrub(prompt, false)

			if strings.Contains(cleaned, secret) {
				t.Fatalf("cleaned output still contains the raw secret: %q", cleaned)
			}
			want := "[REDACTED:" + kind + "]"
			if !strings.Contains(cleaned, want) {
				t.Fatalf("cleaned = %q, want it to contain %q", cleaned, want)
			}
			if len(redactions) == 0 {
				t.Fatal("expected at least one redaction, got none")
			}
			found := false
			for _, r := range redactions {
				if r.Kind == kind {
					found = true
				}
				// Structural guarantee, not just a convention: Redaction
				// has no field capable of holding matched text.
				if r.Kind == "" {
					t.Fatal("redaction with empty Kind")
				}
			}
			if !found {
				t.Fatalf("redactions = %+v, want a Redaction with Kind=%q", redactions, kind)
			}
		})
	}
}

// 2026-11-30 red-team F3: a zero-width space or a bidi control inside a key
// breaks the \b-anchored patterns, so it was redacted nowhere. neutralizeInvisible
// runs first now, so the patterns see the real bytes.
func TestScrub_InvisibleCharactersDoNotHideAKey(t *testing.T) {
	zwsp := string(rune(0x200b))
	rlo := string(rune(0x202e))
	wordJoiner := string(rune(0x2060))
	bom := string(rune(0xfeff))

	key := fakeSecrets["anthropic_key"]
	gh := fakeSecrets["github_token"]
	cases := map[string]string{
		"zwsp splits the prefix":  "key: sk-ant" + zwsp + key[len("sk-ant"):],
		"zwsp mid-token":          "key: " + key[:20] + zwsp + key[20:],
		"word joiner in gh token": "tok: gh" + wordJoiner + gh[len("gh"):],
		"bom before the key":      "key: " + bom + key,
		"rlo wrapping the key":    "key: " + rlo + key + rlo,
	}
	for name, prompt := range cases {
		t.Run(name, func(t *testing.T) {
			cleaned, redactions := scrub(prompt, false)
			if len(redactions) == 0 {
				t.Fatalf("no redaction: an invisible character hid the key in %q", cleaned)
			}
			// No fragment of the real key may survive (the split halves included).
			for _, frag := range []string{key, gh, key[len("sk-ant"):], gh[len("gh"):], key[20:]} {
				if len(frag) >= 12 && strings.Contains(cleaned, frag) {
					t.Fatalf("a key fragment survived: %q in %q", frag, cleaned)
				}
			}
			// The invisible characters themselves are gone from the output.
			for _, inv := range []string{zwsp, rlo, wordJoiner, bom} {
				if strings.Contains(cleaned, inv) {
					t.Errorf("an invisible character survived into %q", cleaned)
				}
			}
		})
	}
}

// A no-break space becomes an ordinary space; ordinary text is otherwise
// unchanged, so the normalisation cannot corrupt a benign prompt.
func TestScrub_NeutralizeInvisibleLeavesOrdinaryTextAlone(t *testing.T) {
	if got := neutralizeInvisible("plain ascii, nothing to do"); got != "plain ascii, nothing to do" {
		t.Errorf("neutralizeInvisible changed ordinary text: %q", got)
	}
	if got := neutralizeInvisible("a" + string(rune(0x00a0)) + "b"); got != "a b" {
		t.Errorf("NBSP not mapped to a space: %q", got)
	}
	// Invalid UTF-8 is passed through, not inflated to U+FFFD (toolresult.go trap).
	bad := "ok\x9bmore"
	if got := neutralizeInvisible(bad); got != bad {
		t.Errorf("invalid byte was rewritten: %q", got)
	}
}

func TestScrub_FalsePositives(t *testing.T) {
	cases := map[string]string{
		"variable_name_substring": "var skipList []string; skipList = append(skipList, x)",
		"too_short_aws_prefix":    "the value AKIAA appears here, only 5 chars, not a real key",
		"unrelated_base64_blob":   "token: eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U",
		"ssh_public_key_comment":  "# ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKp8x3f9example user@example.com",
		"short_generic_prefix":    "sk-tiny is not long enough to be a real key (only 4 chars after sk-)",
	}

	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			cleaned, redactions := scrub(text, false)
			if cleaned != text {
				t.Errorf("cleaned = %q, want unchanged %q", cleaned, text)
			}
			if len(redactions) != 0 {
				t.Errorf("redactions = %+v, want none (false positive)", redactions)
			}
		})
	}
}

func TestScrub_Disabled(t *testing.T) {
	prompt := "here is my key: " + fakeSecrets["openai_key"]
	cleaned, redactions := scrub(prompt, true)

	if cleaned != prompt {
		t.Errorf("cleaned = %q, want unchanged input when disabled", cleaned)
	}
	if redactions != nil {
		t.Errorf("redactions = %+v, want nil when disabled", redactions)
	}
}

func TestScrub_NoMatchesReturnsNilRedactions(t *testing.T) {
	_, redactions := scrub("just an ordinary prompt with no secrets in it", false)
	if redactions != nil {
		t.Errorf("redactions = %+v, want nil when nothing matched", redactions)
	}
}

func TestRedactionKinds(t *testing.T) {
	redactions := []Redaction{{Kind: "openai_key"}, {Kind: "aws_access_key"}}
	kinds := redactionKinds(redactions)
	want := []string{"openai_key", "aws_access_key"}
	if len(kinds) != len(want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Errorf("kinds[%d] = %q, want %q", i, kinds[i], want[i])
		}
	}
}

// Redaction must not carry offsets, because the ones it used to carry were
// wrong (L6).
//
// scrub applies its patterns in sequence, each rewriting the string for the
// next, so an offset recorded during pattern N indexed a string that no longer
// existed once pattern N+1 had run. This test pins the removal by construction:
// the struct has one field, so there is nowhere for a stale offset to live, and
// a future change that reintroduces one has to delete this test to compile.
//
// The scenario below is the one that produced the wrong numbers — two different
// kinds in one text, where the first replacement changes the length of
// everything after it.
func TestScrub_RedactionCarriesKindOnly(t *testing.T) {
	if n := reflect.TypeOf(Redaction{}).NumField(); n != 1 {
		t.Fatalf("Redaction has %d fields; it must carry Kind and nothing else — offsets computed across scrub's sequential passes are stale by construction", n)
	}

	text := "OPENAI_KEY=sk-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA and AKIAIOSFODNN7EXAMPLE"
	cleaned, redactions := scrub(text, false)

	if len(redactions) < 2 {
		t.Fatalf("expected both kinds to be found, got %v", redactionKinds(redactions))
	}
	if strings.Contains(cleaned, "sk-AAAA") || strings.Contains(cleaned, "AKIAIOSFODNN7EXAMPLE") {
		t.Errorf("cleaned still carries secret material: %q", cleaned)
	}
	for _, k := range redactionKinds(redactions) {
		if k == "" {
			t.Error("a redaction has an empty Kind")
		}
	}
}
