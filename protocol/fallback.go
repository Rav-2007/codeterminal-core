package protocol

// DegradedProviderFallback is the notice on an answer the BACKUP gave: the
// provider in use could not answer (its daily limit, its key refused, its
// credit spent, or down after its retries), and the daemon asked the backup
// key the user added, or a model server running on this computer when they
// added none. Its Detail says who answered, why, and when the provider in use
// is tried again; Metadata carries "backup", "model" and, when known, "until"
// (RFC 3339).
//
// It is a notice and never a question: a headless run or a scheduled job has
// nobody to ask, and the owner chose "switch, and say so on the answer"
// (2026-12-12).
const DegradedProviderFallback = "provider_fallback"

// FeatureBackupKey: the daemon keeps a BACKUP key (ConnectRequest.Backup). A
// client sends a request with Backup only to a daemon that names this: an
// older daemon ignores the field and would take the key as the key in use,
// replacing it (2026-12-12).
const FeatureBackupKey = "backup_key"
