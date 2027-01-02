package ui

import (
	"errors"
	"strings"
	"testing"

	"github.com/net2share/go-corelib/tui"
)

// The field shows only the reason for the last wrong answer.
func TestAskShowsOneReason(t *testing.T) {
	defer func(old func(tui.InputConfig) (string, bool, error)) { RunInput = old }(RunInput)
	answers := []string{"one", "two", "good"}
	var shown []string
	RunInput = func(c tui.InputConfig) (string, bool, error) {
		shown = append(shown, c.Description)
		return answers[len(shown)-1], true, nil
	}
	value, ok, err := Ask(tui.InputConfig{Description: "Hint"}, func(v string) error {
		if v != "good" {
			return errors.New("not " + v)
		}
		return nil
	}, nil)
	if value != "good" || !ok || err != nil {
		t.Errorf("got %q, %v, %v", value, ok, err)
	}
	if shown[0] != "Hint" || !strings.Contains(shown[1], "not one") || strings.Contains(shown[2], "not one") || !strings.Contains(shown[2], "Hint") || !strings.Contains(shown[2], "not two") {
		t.Errorf("shown: %q", shown)
	}
}

// A link is longer than a small screen has room for, above the reason. The
// reason names the way through the menu, not a command.
func TestAskDropsLinks(t *testing.T) {
	defer func(old func(tui.InputConfig) (string, bool, error)) { RunInput = old }(RunInput)
	answers := []string{"dnst://wrong", "good"}
	var shown []tui.InputConfig
	RunInput = func(c tui.InputConfig) (string, bool, error) {
		shown = append(shown, c)
		return answers[len(shown)-1], true, nil
	}
	if _, _, err := Ask(tui.InputConfig{}, func(v string) error {
		if v != "good" {
			return errors.New("made by 'dnstm reverse add'")
		}
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	if shown[1].Value != "" || strings.Contains(shown[1].Description, "dnstm") || !strings.Contains(shown[1].Description, "Reverse tunnels") {
		t.Errorf("%+v", shown[1])
	}
}

// Advice about an answer leads back to the field, without the reason of an
// earlier wrong answer. An emptied field does not take the answer again.
func TestAskAdvises(t *testing.T) {
	defer func(input func(tui.InputConfig) (string, bool, error), menu func(tui.MenuConfig) (string, error)) {
		RunInput, RunMenu = input, menu
	}(RunInput, RunMenu)
	typed := []string{"wrong", "poor", "", "good"}
	var shown []tui.InputConfig
	RunInput = func(c tui.InputConfig) (string, bool, error) {
		shown = append(shown, c)
		return typed[len(shown)-1], true, nil
	}
	RunMenu = func(c tui.MenuConfig) (string, error) { return c.Options[c.Selected].Value, nil }
	value, ok, err := Ask(tui.InputConfig{Description: "Hint"}, func(v string) error {
		if v == "wrong" || v == "" {
			return errors.New("not '" + v + "'")
		}
		return nil
	}, func(v string) *tui.ConfirmConfig {
		if v == "poor" {
			return &tui.ConfirmConfig{Title: "Better?", Default: true}
		}
		return nil
	})
	if value != "good" || !ok || err != nil || len(shown) != 4 || shown[2].Value != "poor" || shown[2].Description != "Hint" || !strings.Contains(shown[3].Description, "not ''") {
		t.Errorf("got %q, %v, %v: %+v", value, ok, err, shown)
	}
}
