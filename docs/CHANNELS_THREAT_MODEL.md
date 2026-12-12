# Messaging channels — threat model, before any design

Roadmap P4 and phase E2 of the plan of 2026-12-12 ([`ROADMAP.md`](ROADMAP.md)). The roadmap says channels come last, "as thin adapters over headless runs, after a threat model for them". **This is that threat model. Nothing is built or designed: the owner decided on 2026-12-12 that channels wait ("not now"), as the roadmap orders them last.** It says what a channel would have to hold true, so a design can be judged against it.

**A channel**, here, is a part of Mochiii that takes a message sent to the owner's bot on a chat service (Telegram, Slack, and the like) and starts a [headless run](HEADLESS.md) on the owner's computer. The run's answer goes back to the chat.

## What is new

Every existing way into the agent starts with a person at this computer. Even jobs only run what a person typed at a terminal ([`SCHEDULER.md`](SCHEDULER.md)). A channel adds four things nothing in Mochiii does today:

1. **A question that comes from the network.** Whoever can send a message to the bot can start a run on this computer.
2. **An answer that leaves for a third party.** The chat service stores it. Bot chats are not end-to-end encrypted on the common services.
3. **A long-lived credential for that service** (a bot token).
4. **Something that keeps running**, waiting for messages, where today nothing of Mochiii runs between questions.

Like the GitHub crossing ([`GITHUB_THREAT_MODEL.md`](GITHUB_THREAT_MODEL.md)), this would be a new trust boundary, recorded in its own document.

## The threats, and the rule each one needs

| # | Threat | The rule a design must hold |
|---|---|---|
| C1 | **Someone else messages the bot.** A bot is public: anyone who finds its name can write to it. | Only senders on an allow-list run anything, checked against the identity the service itself authenticates (a numeric user id, not a display name). Everyone else gets no answer at all, so the bot does not confirm it exists. Only a person at a terminal sets the allow-list, as with jobs. |
| C2 | **A forged sender.** Email's `From:` is written by whoever sends the mail, and DKIM vouches for a domain, not for a person. | **Email is not a channel.** Only services whose API itself tells the bot who sent each message qualify. |
| C3 | **The message is hostile text.** It is a prompt, it can quote or forward anyone's words, and it can be crafted to steer the model. | It is a headless run: the daemon decides every tool from flags fixed when the channel was set up, never from the message. `run_command` is never offered, and nothing is read outside the project ([`HEADLESS.md`](HEADLESS.md)). The message is the question, never configuration: it cannot choose the model, the project, the flags or the limits. |
| C4 | **A changed file nobody reviewed.** The owner is away from the code, and the checkout may hold work in progress. | **A channel never writes files.** It proposes, like a job, and the changes are applied only at the terminal (`mochiii jobs apply` in [`SCHEDULER_NEXT_DESIGN.md`](SCHEDULER_NEXT_DESIGN.md) is that path). A yes typed into a chat is not enough: whoever holds the phone, or the chat account, could type it. |
| C5 | **The chat account is taken over.** Then the attacker is on the allow-list. | What C3 and C4 allow is all they get: read the project, propose changes, within the run's caps. Web access and MCP servers are off unless the owner turned them on for the channel at the terminal. `mochiii channels off` at the terminal stops it. Every run is listed at the next launch, as job runs are. |
| C6 | **The project leaves the machine.** The answer, with any code it quotes, is stored by the chat service. Today code reaches only the model provider. | This is a second place code goes, and it is the owner's decision with that stated in the setup prompt. Answers pass through the same scrubber as everything else, so keys and tokens are redacted. A length cap keeps an answer from carrying a whole file. |
| C7 | **Links in the answer.** The chat app renders them, with previews; a steered model can write a convincing one. | Answers are sent as plain text with link previews off, and never with buttons or other markup built from model text. |
| C8 | **The bot token leaks.** | It is kept as the provider key and the GitHub token are: in `~/.mochiii`, mode 0600, never in an environment, argument list, log or answer, and on the scrubber's list. The agent cannot read `.mochiii`. |
| C9 | **A listening port.** | None. A channel asks the service for messages (Telegram's long polling, Slack's Socket Mode), so nothing on this computer accepts connections. A service that can only push to a public URL does not qualify. |
| C10 | **A flood of messages,** to spend the owner's money or keep the computer busy. | One run at a time per channel, and a short queue: messages beyond it are dropped and the sender is told. Every run is capped as a job's is (tokens or dollars, and time), and today's limit (`/budget`) covers channels too. |
| C11 | **Old messages run late.** Messages that queued while the computer was off would all run when it comes back. | A message older than a few minutes when it arrives is not run, and the sender is told it was too old. |
| C12 | **Group chats.** In a group, the bot sees messages from people who are not the owner. | Direct messages only. A message from a group is ignored, even from someone on the allow-list. |
| C13 | **A run that needs a yes.** Nobody is at the terminal. | The answer is no, as in every headless run, and the chat answer says what was refused. |

## What it keeps running, and how

The part that waits for messages would be a user service, started by the same timers jobs use (systemd, launchd, Task Scheduler), and stopped by `mochiii channels off`. It holds the bot token and nothing else. It starts each run as a headless run, the way a job's run starts. It never runs a tool itself.

## What this does not cover

- **The chat service sees everything.** A channel trusts the service with the questions and answers, and with the claim of who sent them. No rule of Mochiii's changes that.
- **The service's own outages and policies.** If the service is down, or ends bot access, the channel stops; nothing on this computer depends on it otherwise.

A config that allows `run_command` gives the chat's agent a shell, but not a channel's: a headless run never has `run_command` ([`SCHEDULER.md`](SCHEDULER.md)), whatever the config.

## What the owner decides before a design

1. **Whether to have channels at all.** The roadmap says Mochiii is a coding-first operator, not a general assistant, and that channels come last.
2. **Which service first.** The recommendation is Telegram: its Bot API is HTTPS with long polling, so no port and no new dependency. Its user ids are numeric and authenticated by Telegram. Slack's Socket Mode is the second choice.
3. **Accepting C6:** answers, with any code in them, stored by that service.

Each rule above becomes a test that fails when the rule is taken out, in the design that follows.
