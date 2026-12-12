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
