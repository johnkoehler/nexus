package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDotEnv(t *testing.T) {
	tests := []struct {
		name       string
		fileExists bool
		contents   string
		preset     map[string]string
		want       map[string]string
	}{
		{
			name:       "missing file is a no-op",
			fileExists: false,
			want:       map[string]string{},
		},
		{
			name:     "parses simple and quoted values, skips blanks and comments",
			contents: "\n# comment\nFOO=bar\nBAZ=\"quoted value\"\nQUX='single quoted'\n",
			want: map[string]string{
				"FOO": "bar",
				"BAZ": "quoted value",
				"QUX": "single quoted",
			},
		},
		{
			name:     "existing env var takes precedence over .env",
			contents: "FOO=from_dotenv\n",
			preset:   map[string]string{"FOO": "from_shell"},
			want:     map[string]string{"FOO": "from_shell"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k := range tt.want {
				t.Setenv(k, "")
				os.Unsetenv(k)
			}
			for k, v := range tt.preset {
				t.Setenv(k, v)
			}

			path := filepath.Join(t.TempDir(), ".env")
			if tt.fileExists || tt.contents != "" {
				if err := os.WriteFile(path, []byte(tt.contents), 0o600); err != nil {
					t.Fatalf("write fixture .env: %v", err)
				}
			}

			if err := LoadDotEnv(path); err != nil {
				t.Fatalf("LoadDotEnv() error = %v", err)
			}

			for k, want := range tt.want {
				if got := os.Getenv(k); got != want {
					t.Errorf("env %s = %q, want %q", k, got, want)
				}
			}
		})
	}
}
