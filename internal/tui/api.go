package tui

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Akshat030307/joypad/internal/api"
)

func (a *App) apiState() api.State {
	st := api.State{Models: a.lib, Context: a.cfg.Context, Device: a.cfg.Device}
	if a.model != nil {
		st.Current = a.model.Path
	}
	return st
}

// startAPI opens the local API, or says why it could not.
func (a *App) startAPI() bool {
	s, err := api.Start(a.eng, a.cfg.Port, a.apiState(), nil)
	if err != nil {
		a.toastf("the local API is off: %v", err)
		return false
	}
	a.api = s
	return true
}

func (a *App) apiDialog() dialog {
	url := api.URL(a.cfg.Port)
	if a.api != nil {
		return &confirm{title: "Turn off the local API?", body: "Other programs can use your models at " + url + "\n\nFor the key, and settings to paste into OpenCode and others, run: joypad api", yes: "turn off",
			onYes: func(a *App) (dialog, tea.Cmd) {
				s := a.api
				a.api, a.cfg.API = nil, false
				a.saveConfig()
				a.toastf("local API off")
				return nil, func() tea.Msg { s.Close(); return nil }
			}}
	}
	return &confirm{title: "Turn on the local API?",
		body: fmt.Sprintf("Editors and other programs on this computer can then use your models at %s. They need a key, which is made for you. Nothing outside this computer can connect.\n\nIt stays on while joypad is open.", url),
		yes:  "turn on",
		onYes: func(a *App) (dialog, tea.Cmd) {
			if a.startAPI() {
				a.cfg.API = true
				a.saveConfig()
				a.toastf("local API on; run joypad api in a terminal to connect a program")
			}
			return nil, nil
		}}
}
