package handlers

import (
	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/transport"
)

func init() {
	actions.SetBackendHandler(actions.ActionBackendAvailable, HandleBackendAvailable)
}

// HandleBackendAvailable shows available backend types.
func HandleBackendAvailable(ctx *actions.Context) error {
	if err := CheckRequirements(ctx, true, false); err != nil {
		return err
	}

	// Build info config for TUI
	infoCfg := actions.InfoConfig{
		Title: "Available Backend Types",
	}

	section := actions.InfoSection{}

	for _, t := range config.GetBackendTypes() {
		info := config.GetBackendTypeInfo(t)
		if info == nil {
			continue
		}

		status := backendTypeStatus(info)

		section.Rows = append(section.Rows, actions.InfoRow{
			Columns: []string{string(info.Type), status, info.Description},
		})
	}
	infoCfg.Sections = append(infoCfg.Sections, section)

	// Display using TUI in interactive mode
	if ctx.IsInteractive {
		return ctx.Output.ShowInfo(infoCfg)
	}

	// CLI mode - print to console
	ctx.Output.Println()
	ctx.Output.Println("Available Backend Types")
	ctx.Output.Separator(60)
	ctx.Output.Println()

	ctx.Output.Printf("%-16s %-16s %s\n", "TYPE", "STATUS", "DESCRIPTION")
	ctx.Output.Separator(60)

	for _, t := range config.GetBackendTypes() {
		info := config.GetBackendTypeInfo(t)
		if info == nil {
			continue
		}

		status := backendTypeStatus(info)

		ctx.Output.Printf("%-16s %-16s %s\n",
			info.Type, status, info.Description)
	}

	ctx.Output.Println()

	return nil
}

// backendTypeStatus says whether a backend type can be used here.
func backendTypeStatus(info *config.BackendTypeInfo) string {
	if transport.BackendAvailable(info.Type) != nil {
		return "[unavailable on " + binary.Platform() + "]"
	}
	switch info.Category {
	case config.CategoryBuiltIn:
		if info.IsInstalled() {
			return "[installed]"
		}
		return "[not installed]"
	case config.CategorySystem:
		return "[system]"
	case config.CategoryCustom:
		return "[always]"
	}
	return "available"
}
