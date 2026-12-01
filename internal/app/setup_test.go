package app

import (
	"bytes"
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestSetupNPXLauncher(t *testing.T) {
	for _, platform := range []string{"windows", "linux", "darwin"} {
		got := npxMCPLauncher(options{}, platform)
		command := "npx"
		args := []string{"-y", "session-archaeologist@latest", "mcp"}
		if platform == "windows" {
			command = "cmd"
			args = append([]string{"/d", "/c", "npx"}, args...)
		}
		if got["command"] != command || !reflect.DeepEqual(got["args"], args) {
			t.Fatalf("%s: %v", platform, got)
		}
	}
}

func TestSetupSkipAndInvalidSelection(t *testing.T) {
	for _, tc := range []struct {
		input string
		fail  bool
	}{{"\n", false}, {"1 invalid\n", true}, {"999\n", true}} {
		var out bytes.Buffer
		err := runSetup(context.Background(), nil, strings.NewReader(tc.input), &out)
		if (err != nil) != tc.fail {
			t.Fatalf("input %q: %v", tc.input, err)
		}
		if !strings.Contains(out.String(), "Enter numbers") {
			t.Fatal("missing selection prompt")
		}
	}
}
