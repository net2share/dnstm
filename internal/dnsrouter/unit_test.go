package dnsrouter

import (
	"testing"

	"github.com/net2share/dnstm/internal/golden"
	"github.com/net2share/dnstm/internal/service"
)

func TestUnitText(t *testing.T) {
	text, err := service.RenderUnit(NewService().unit())
	if err != nil {
		t.Fatal(err)
	}
	golden.Check(t, "dnsrouter.service", text)
}
