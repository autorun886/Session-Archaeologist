package history

import "testing"

func TestNormalizeResumeCommands(t *testing.T) {
	for _, command := range []string{"codex resume 01a23582-c0cd-7b72-8ef0-8da8977fffad", "claude --resume 01a23582-c0cd-7b72-8ef0-8da8977fffad", "opencode -s ses_example"} {
		if _, err := NormalizeSelector(command); err != nil {
			t.Fatal(err)
		}
	}
}
