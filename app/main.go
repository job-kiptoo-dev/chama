// Command app is the Chama treasurer app (desktop and Android).
package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"

	"chama/app/internal/ui"
)

const appID = "ke.chama.treasurer"

func main() {
	a := app.NewWithID(appID)
	w := a.NewWindow("Chama")
	t := ui.New(a, w, ui.Options{})
	w.SetContent(t.Content())
	w.Resize(fyne.NewSize(420, 760))
	// Fetch once the event loop runs so fyne.Do callbacks have a driver.
	a.Lifecycle().SetOnStarted(t.Start)
	w.ShowAndRun()
}
