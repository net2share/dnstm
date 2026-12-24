//go:build linux

package testserver

import (
	"fmt"
	"strings"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/notice"
)

// Run runs a handler as the command line does, with flag values and
// arguments, and returns what it printed.
func (s *Server) Run(handler actions.Handler, values map[string]any, args ...string) (*Output, error) {
	out := &Output{}
	given := make(map[string]bool)
	for name := range values {
		given[name] = true
	}
	defer notice.SetWarner(out.Warning)()
	err := handler(&actions.Context{Args: args, Values: values, Given: given, Output: out})
	return out, err
}

// Output records what a handler prints.
type Output struct {
	Lines    []string
	Warnings []string
}

func (o *Output) add(text string) { o.Lines = append(o.Lines, strings.Split(text, "\n")...) }

func (o *Output) Printf(format string, args ...any) { o.add(fmt.Sprintf(format, args...)) }
func (o *Output) Println(args ...any)               { o.add(fmt.Sprint(args...)) }
func (o *Output) Info(msg string)                   { o.add(msg) }
func (o *Output) Success(msg string)                { o.add(msg) }
func (o *Output) Warning(msg string)                { o.Warnings = append(o.Warnings, msg) }
func (o *Output) Error(msg string)                  { o.add("error: " + msg) }
func (o *Output) Status(msg string)                 { o.add(msg) }
func (o *Output) Step(_, _ int, msg string)         { o.add(msg) }
func (o *Output) Box(title string, lines []string)  { o.add(title); o.add(strings.Join(lines, "\n")) }
func (o *Output) KV(key, value string) string       { return key + ": " + value }
func (o *Output) Separator(int)                     {}
func (o *Output) BeginProgress(title string)        { o.add(title) }
func (o *Output) EndProgress()                      {}
func (o *Output) DismissProgress()                  {}

func (o *Output) ShowInfo(cfg actions.InfoConfig) error {
	o.add(cfg.Title)
	for _, section := range cfg.Sections {
		o.add(fmt.Sprintf("%+v", section))
	}
	return nil
}
