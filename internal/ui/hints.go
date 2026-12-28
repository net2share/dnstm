package ui

import (
	"regexp"
	"strings"
)

var command = regexp.MustCompile(`'dnstm ([a-z][^'\n]*)'`)

// inMenu says where the menu has what a command does. TAG stands for the
// command's tag, or for the tunnel or backend if it has none.
var inMenu = map[string]string{
	"install":       "Install in the main menu",
	"update":        "Update in the main menu",
	"router start":  "Router → Start/Restart",
	"router switch": "Router → Switch Active",
	"router mode":   "Router → Mode",
	"tunnel list":   "Tunnels",
	"tunnel add":    "Tunnels → Add",
	"tunnel start":  "Tunnels → TAG → Start",
	"tunnel share":  "Tunnels → TAG → Share",
	"tunnel logs":   "Tunnels → TAG → Logs",
	"tunnel remove": "Tunnels → TAG → Remove",
	"backend list":  "Backends",
	"backend add":   "Backends → Add",
	"backend auth":  "Backends → TAG → Authentication",
}

// MenuText puts the way through the menu in place of the commands that text
// names. One that the menu does not have stays.
func MenuText(text string) string {
	return command.ReplaceAllStringFunc(text, func(quoted string) string {
		args := strings.Fields(command.FindStringSubmatch(quoted)[1])
		tag := "the " + args[0]
		if i := len(args) - 2; i > 0 && args[i] == "-t" {
			if args[i+1] != "<tag>" {
				tag = args[i+1]
			}
			args = args[:i]
		}
		name := strings.Join(args, " ")
		name = strings.TrimSuffix(name, " single") // router mode
		path, ok := inMenu[name]
		if !ok {
			return quoted
		}
		return strings.Replace(path, "TAG", tag, 1)
	})
}
