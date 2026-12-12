# A backup provider

Roadmap C1. The owner's decisions, 2026-12-12. Built on `feat/provider-fallback`.

## What it is for

Mochiii talks to one provider at a time, through one key. When that provider can't
answer, the person used to get an error and nothing else. This happened in a real
report on Gemini's free plan: the daily request limit ran out and every question
failed until the next day.

With a backup, the question is answered anyway. The answer says who gave it, and
when Mochiii will go back to the provider in use.

## The owner's three decisions

1. **What the backup is.** The person can add a second key with `/connect backup`.
   If they haven't, Mochiii uses a model server running on this computer (Ollama,
   LM Studio, llama.cpp or vLLM), if one is running. If neither exists, nothing
   changes: the person sees the provider's own failure, as before.
2. **When it is asked.** Only when the provider in use can't answer. Its normal
   retries and waits come first, and a short rate limit is still waited out with
   its countdown.
3. **What the person is told.** Each answer the backup gives carries one line, in
   the terminal and in VS Code, for example:
   `answered by Groq (llama-3.3-70b): Gemini's daily request limit is used up;
   Mochiii asks Gemini again at 08:00, or as soon as you connect another key`.

## "Can't answer", exactly

| The provider in use … | Backup asked? | Backup answers until |
|---|---|---|
| hit its daily request limit | yes | the reset the provider gave, or 1 hour if it gave none |
| reports the credit or spending limit is used up | yes | 30 minutes |
| refused the key | yes | 30 minutes |
| is still rate-limiting after its retries | yes | 5 minutes |
| is unreachable or failing (5xx, no answer, a stalled stream) | yes | 5 minutes |
| said the request is too large, or invalid | no: another provider would fail it too | — |
| refused the request under the privacy routing | no: the routing is a rule, not an outage | — |
| doesn't offer the model on this plan | no | — |
| was still working when the time ran out | no | — |
| had already started showing the answer | **never**: the answer would be shown twice | — |
| failed because the person cancelled | no | — |

While the provider in use is marked down, questions go straight to the backup and
the provider isn't asked. When the time in the table has passed, it is asked again
automatically. Connecting a different key or provider means it is asked again at
once, because it is a different provider in use. If the backup fails too, the
person sees the error from the provider in use, since that is the one they can
act on.

## Privacy

A backup sees the question, so only these are ever asked:

- a key the person added;
- a server on this computer.

Zero data retention (`zdr` in models.json, or data collection `deny`) is a routing
rule. The daemon sends it only to providers that accept routing: OpenRouter, and
addresses it doesn't recognise.

- If the provider in use is sent the rule, a remote backup is asked only if it is
  sent the same rule, so it enforces the rule too. A server on this computer can
  always be asked.
- If the provider in use takes no routing (Gemini, Groq and the like), the rule was
  never in force for the turn, so it doesn't block a backup. The default models.json
  asks for the rule on every turn.

The drill found the second case: at first every remote backup was refused, because
the rule was applied everywhere.

In proxy mode (`MOCHIII_USE_PROXY`) nothing falls back, because the managed proxy
is the provider. `/connect backup` says so and saves nothing.

## The backup key

- Stored in `~/.mochiii/backup-credentials.json`, beside `credentials.json`, with
  the same 0600 permissions. The agent can't read either file (the whole
  `.mochiii` folder is refused).
- Checked with its provider when it is connected, the same way as the key in use.
  A key the provider refuses is not stored.
- Never becomes the key in use. It can't be the key in use either, because that
  key would fail in the same way.
- Answers with its own model: the one found when it was connected. For OpenRouter,
  that is models.json's default tier. It never gets the provider in use's model
  name, which another provider wouldn't recognise.
- Registered with the credential scrubber from the moment the daemon holds it.

```text
/connect backup                  # paste a key; its prefix says whose it is
/connect backup groq             # paste a key for that provider
/connect backup http://localhost:11434/v1   # a server on this computer, no key
/connect backup show             # what the backup is (masked)
/connect backup forget           # remove the backup key
```

A key typed on the command line is refused, as with `/connect`. A backup goes only to
a daemon whose handshake names `backup_key`: an older one would take it as the key in use.

## Where it lives

- `daemon/fallback.go`: the router.
  - `streamWithRetry` is every model call. It asks the provider in use through
    `streamWithRetryOn` (`daemon/retry.go`), then the backup.
  - It also holds the "can't answer" table, the down-until record, how the backup
    is chosen, and the notice.
- `daemon/backupcred.go`: `/connect backup`.
- The notice is `protocol.DegradedProviderFallback`. It is sent on the turn's own
  stream on both the plain path and the agent path, at most once per turn for each
  backup.
- `clients/tui/connectbackup.go` and `clients/vscode/src/connectFlow.ts`: the forms.
  The terminal prints the notice in the transcript; VS Code shows every notice.

## Tests

- `daemon/fallback_test.go` and `clients/tui/connectbackup_test.go` use stand-in
  providers on this computer, so nothing is spent.
- Each rule was removed in turn: 14 rules, each caught by a failing test.
