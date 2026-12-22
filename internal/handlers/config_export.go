package handlers

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/net2share/dnstm/internal/actions"
)

func init() {
	actions.SetConfigHandler(actions.ActionConfigExport, HandleConfigExport)
}

// HandleConfigExport exports the current configuration.
func HandleConfigExport(ctx *actions.Context) error {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return err
	}

	// Marshal to pretty JSON
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	// Check if output file is specified
	outputFile := ctx.GetString("file")
	if outputFile != "" {
		if err := writeExport(outputFile, data); err != nil {
			return fmt.Errorf("failed to write to file: %w", err)
		}

		ctx.Output.Success(fmt.Sprintf("Configuration exported to %s", outputFile))
		return nil
	}

	// Output to stdout
	fmt.Println(string(data))

	return nil
}

// writeExport writes the export, which holds passwords, to path. A regular
// file, new or existing, is set to mode 0640 before anything is written, so
// an existing world-readable file does not keep its mode; a device such as
// /dev/stdout is written as it is.
func writeExport(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0640)
	if err != nil {
		return err
	}
	if fi, err := f.Stat(); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm() != 0640 {
		if err := f.Chmod(0640); err != nil {
			f.Close()
			return err
		}
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
