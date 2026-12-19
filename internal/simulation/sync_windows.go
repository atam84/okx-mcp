package simulation

// On Windows a directory handle cannot be flushed like a regular file.
// The journal file itself is synced before publication on every platform.
func syncJournal(string) error { return nil }
