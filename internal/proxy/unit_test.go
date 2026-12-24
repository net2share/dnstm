package proxy

import (
	"testing"

	"github.com/net2share/dnstm/internal/golden"
	"github.com/net2share/dnstm/internal/service"
)

func TestUnitText(t *testing.T) {
	text, err := service.RenderUnit(unit())
	if err != nil {
		t.Fatal(err)
	}
	golden.Check(t, "proxy.service", text)
}
