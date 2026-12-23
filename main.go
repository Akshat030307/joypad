// Joypad is a terminal app for chatting with, quantizing, comparing and
// benchmarking local language models.
package main

import (
	"fmt"
	"os"

	"github.com/Akshat030307/joypad/internal/tui"
)

const usage = `joypad: run, quantize and compare local models

  joypad                     open the app; tools work in the current folder
  joypad -c                  open the app with your latest chat
  joypad chats               open the app with the list of your chats
  joypad list [--json]       print every model found on this computer
  joypad serve [NAME QUANT]  let other programs use your models, without the app
  joypad api [--json]        show how to connect them, for example OpenCode
  joypad finetune NAME [QUANT] --data FILE [--passes N]
                             teach a model from your own data, without the app
  joypad weekly              show this week's models to test
  joypad weekly get 1 3      download picks by number
  joypad weekly --refresh    fetch a new list now (--notify: and say so on the desktop)
  joypad rm NAME [QUANT]     delete a model, after asking
                               --trash  move it to the trash instead
                               --yes    do not ask
  joypad setup               download the llama.cpp engine (done the first time anyway)
                               --cpu  the engine for the processor only
                               --gpu  the GPU engine, or why it cannot run here
  joypad --version           the app and engine versions, for bug reports
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "joypad:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		if err := ready(); err != nil {
			return err
		}
		return tui.Run(tui.Start{})
	}
	switch args[0] {
	case "setup":
		return setup(args[1:])
	case "chats", "-c", "--continue":
		if err := ready(); err != nil {
			return err
		}
		return tui.Run(tui.Start{Chats: args[0] == "chats", Continue: args[0] != "chats"})
	case "serve":
		return serve(args[1:])
	case "api":
		return apiInfo(args[1:])
	case "finetune":
		return finetune(args[1:])
	case "list":
		return list(args[1:])
	case "weekly":
		return weeklyCmd(args[1:])
	case "rm":
		return rm(args[1:])
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "version", "-v", "--version":
		printVersion()
		return nil
	}
	fmt.Fprint(os.Stderr, usage)
	return fmt.Errorf("unknown command %q", args[0])
}
