package configenv

import (
	"strings"
	"testing"
)

func TestRejectLegacySettingsWithoutPrintingValues(t *testing.T) {
	for _, env := range [][]string{{"CYBERFIELD_MASTER_KEY=private-example"}, {"SYSFIELD_MASTER_KEY=new", "CYBERFIELD_MASTER_KEY=private-example"}} {
		err := RejectLegacy(env)
		if err == nil || strings.Contains(err.Error(), "private-example") {
			t.Fatalf("missing or unsafe legacy rejection")
		}
	}
	if err := RejectLegacy([]string{"SYSFIELD_MASTER_KEY=private-example", "SYSBOX_API_TOKEN=other"}); err != nil {
		t.Fatal(err)
	}
}
