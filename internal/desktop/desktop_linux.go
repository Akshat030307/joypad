package desktop

// Notify shows a desktop notification.
func Notify(title, body string) error {
	return run(nil, "notify-send", "-a", "Joypad", title, body)
}

// Trash moves files to the desktop trash.
func Trash(paths []string) error {
	return run(nil, "gio", append([]string{"trash", "--"}, paths...)...)
}
