package handlers

import (
	"encoding/json"
	"errors"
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
// file is first stripped of any permission beyond 0640 (a new one is
// created 0640 less the umask), and only then emptied and written, so a
// chmod that fails leaves the file as it was. A device such as /dev/stdout
// is written as it is.
func writeExport(path string, data []byte) error {
	_, statErr := os.Stat(path)
	created := errors.Is(statErr, os.ErrNotExist)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0640)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if fi.Mode().IsRegular() {
		if perm := fi.Mode().Perm(); perm&^0640 != 0 {
			if err := f.Chmod(perm & 0640); err != nil {
				if created { // a file system that fixes modes, such as FAT
					os.Remove(path)
				}
				return fmt.Errorf("cannot restrict the file's mode (the export holds passwords): %w", err)
			}
		}
		if err := f.Truncate(0); err != nil {
			return err
		}
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Close()
}
