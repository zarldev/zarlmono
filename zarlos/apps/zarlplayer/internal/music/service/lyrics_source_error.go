package service

// sourceLyricsError keeps a provider's failure identity while letting the UI
// attribute it without displaying arbitrary network/database error text.
type sourceLyricsError struct{ cause error }

func (e *sourceLyricsError) Error() string        { return "LRCLIB lyrics unavailable" }
func (e *sourceLyricsError) Unwrap() error        { return e.cause }
func (e *sourceLyricsError) LyricsSource() string { return sourceLRCLIB }
