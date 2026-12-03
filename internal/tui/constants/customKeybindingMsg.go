package constants

// CustomKeybindingConfirmedMsg is sent after the user confirmed (y) the footer
// prompt of a user-defined keybinding.
type CustomKeybindingConfirmedMsg struct {
	Key string
}
