package protocol

// IMAGES WITH A QUESTION (2026-12-11, docs/IMAGES.md). A picture goes with one
// question the way an @file does: the client sends its PATH, as an
// AttachedOutput of Kind AttachedKindImage -- a path the user dragged in, or a
// file the client wrote for an image on the clipboard -- and the daemon reads
// it, checks it, scales it and encodes it again before the provider sees it.
// An @mention of a project file that is an image is read the same way. What
// was done with each comes back in TokenExtras.Attached, with Kind set.

// FeatureAttachedImages: Kind AttachedKindImage is read and sent to the model.
// A daemon without it ignores the entry, so a client checks before it shows
// an image as attached.
const FeatureAttachedImages = "attached_images"

// AttachedKindImage is AttachedOutput.Kind (and AttachedFile.Kind) for a
// picture. Path is absolute, ~/..., or relative to the project.
const AttachedKindImage = "image"

// DegradedImages: a long task resumed without the pictures it started with.
// They are held in memory for one run of a task, never in its saved state, so
// a resumed run works from what its notes say they showed.
const DegradedImages = "images"
