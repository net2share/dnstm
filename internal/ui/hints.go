package ui

import (
	"regexp"
	"strings"
)

var command = regexp.MustCompile(`'dnstm ([a-z][^'\n]*)'`)

// inMenu says where the menu has what a command does. TAG stands for the
// command's tag, or for the tunnel or backend if it has none, and DOMAIN for its
// domain.
var inMenu = map[string]string{
	"install":        "Install in the main menu",
	"update":         "Update in the main menu",
	"update --force": "Update in the main menu",
	"router start":   "Router → Start/Restart",
	"router switch":  "Router → Switch Active",
	"router mode":    "Router → Mode",
	"tunnel list":    "Tunnels",
	"tunnel add":     "Tunnels → Add",
	"tunnel start":   "Tunnels → TAG → Start",
	"tunnel share":   "Tunnels → TAG → Share",
	"tunnel logs":    "Tunnels → TAG → Logs",
	"tunnel remove":  "Tunnels → TAG → Remove",
	"reverse add":    "Reverse tunnels → This server is restricted",
	"reverse join":   "Reverse tunnels → This server is the way out",
	"reverse list":   "Reverse tunnels",
	"reverse status": "Reverse tunnels → TAG → Status",
	"reverse start":  "Reverse tunnels → TAG → Start",
	"reverse share":  "Reverse tunnels → TAG → Share",
	"reverse remove": "Reverse tunnels → TAG → Remove",
	"backend list":   "Backends",
	"backend status": "Backends → TAG → Status",
	"backend add":    "Backends → Add",
	"backend auth":   "Backends → TAG → Authentication",

	"tunnel domain add --first": "Tunnels → TAG → Domains → DOMAIN → Make it the first",
}

// MenuText puts the way through the menu in place of the commands that text
// names. One that the menu does not have stays.
func MenuText(text string) string {
	return command.ReplaceAllStringFunc(text, func(quoted string) string {
		args := strings.Fields(command.FindStringSubmatch(quoted)[1])
		if n := len(args); n > 3 && args[n-3] == "-t" && args[n-1] == "--force" {
			args = args[:n-1] // the menu asks instead
		}
		domain, first := "", ""
		if n := len(args); n > 3 && args[n-3] == "-d" && args[n-1] == "--first" {
			domain, first, args = args[n-2], " --first", args[:n-3]
		}
		tag := "the " + args[0]
		if args[0] == "reverse" {
			tag = "its name"
		}
		if i := len(args) - 2; i > 0 && args[i] == "-t" {
			if args[i+1] != "<tag>" {
				tag = args[i+1]
			}
			args = args[:i]
		}
		name := strings.Join(args, " ")
		name = strings.TrimSuffix(strings.TrimSuffix(name, " single"), " multi") // router mode
		path, ok := inMenu[name+first]
		if !ok {
			return quoted
		}
		return strings.NewReplacer("TAG", tag, "DOMAIN", domain).Replace(path)
	})
}
