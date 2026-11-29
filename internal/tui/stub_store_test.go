package tui

// index.Store gained SourceTag and SetSourceTag when the vector file format
// moved to version 3. stubStore is declared in app_test.go, which this change
// must not edit, so its two new value-receiver methods live in this file. They
// match the BuildSignature pair next to the type: the stub records no tag.
func (s stubStore) SourceTag() string     { return "" }
func (s stubStore) SetSourceTag(_ string) {}
