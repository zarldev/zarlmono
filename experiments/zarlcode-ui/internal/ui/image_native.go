package ui

import (
	"errors"
	"fmt"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// pickImageFiles runs in a worker started by the attach action while the native
// app is running. Wails dispatches the prompt onto the UI thread and waits for
// its completion callback, so neither the call nor its result wait belongs on
// the UI thread. Cancel returns no paths and no error.
func pickImageFiles() ([]string, error) {
	// Wails on Windows returns an internal, unexported error on cancel.
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return nil, fmt.Errorf("pick image files on %s: %w", runtime.GOOS, errors.ErrUnsupported)
	}
	app := application.Get()
	parent := application.InvokeSyncWithResult(app.Window.Current)
	dialog := app.Dialog.OpenFileWithOptions(&application.OpenFileDialogOptions{
		Title:          "Attach images",
		Window:         parent,
		CanChooseFiles: true,
		Filters: []application.FileFilter{{
			DisplayName: "Images (PNG, JPEG, GIF, WebP)",
			Pattern:     "*.png;*.jpg;*.jpeg;*.gif;*.webp",
		}},
	})
	paths, err := dialog.PromptForMultipleSelection()
	if err != nil {
		return nil, fmt.Errorf("pick image files: %w", err)
	}
	return paths, nil
}
