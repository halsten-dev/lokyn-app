package main

/*
#cgo pkg-config: gtk4
#include <gtk/gtk.h>
*/
import "C"

// setWindowIcon names the icon that the packages install. Wails sets none on Linux, and some
// desktops, such as KDE, do not find the desktop entry of the packages by the ID of the app.
func setWindowIcon() {
	// GTK keeps the name, so it is not freed.
	C.gtk_window_set_default_icon_name(C.CString("lokyn"))
}
