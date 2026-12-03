package forcecommand

import (
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		cmd     string
		wantErr string
	}{
		{name: "should accept a path with arguments", cmd: "/usr/local/bin/backup --nightly"},
		{name: "should accept internal-sftp", cmd: "internal-sftp"},
		{name: "should accept quotes and the original command variable", cmd: `/usr/bin/wrapper "$SSH_ORIGINAL_COMMAND"`},
		{name: "should accept non-ASCII text", cmd: "/opt/sauvegarde/exécuter"},
		{name: "should accept exactly the maximum length", cmd: "/" + strings.Repeat("a", MaxLen-1)},
		{name: "should refuse an empty command", cmd: "", wantErr: "empty"},
		{name: "should refuse a command of only spaces", cmd: "   ", wantErr: "empty"},
		{name: "should refuse a command over the maximum length", cmd: "/" + strings.Repeat("a", MaxLen), wantErr: "longer than"},
		{name: "should refuse invalid UTF-8", cmd: "/bin/\xff", wantErr: "UTF-8"},
		{name: "should refuse a newline", cmd: "/bin/true\n/bin/false", wantErr: "control character"},
		{name: "should refuse a carriage return", cmd: "/bin/true\r", wantErr: "control character"},
		{name: "should refuse a tab", cmd: "/bin/true\t-x", wantErr: "control character"},
		{name: "should refuse a NUL byte", cmd: "/bin/true\x00", wantErr: "control character"},
		{name: "should refuse an escape sequence", cmd: "/bin/true\x1b[2J", wantErr: "control character"},
		{name: "should refuse DEL", cmd: "/bin/true\x7f", wantErr: "control character"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := Validate(tt.cmd)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate(%q) = %v, want nil", tt.cmd, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Validate(%q) = %v, want an error containing %q", tt.cmd, err, tt.wantErr)
			}
		})
	}
}
