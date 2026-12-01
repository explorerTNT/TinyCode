package agent

import (
	"strings"
	"testing"

	"github.com/explorerTNT/TinyCode/internal/config"
	"github.com/explorerTNT/TinyCode/internal/i18n"
	"github.com/explorerTNT/TinyCode/internal/permissions"
)

// The console prints the banner before the first prompt; the TUI turns it
// off because its header shows the same.
func TestRunBannerIsOptional(t *testing.T) {
	for _, show := range []bool{true, false} {
		io := &memIO{}
		a := &Agent{
			config:      config.Default(),
			io:          io,
			ctx:         newContextManager(4096),
			permissions: permissions.New(permissions.ParseMode("ask"), "", func(string) (string, error) { return "", nil }),
			ShowBanner:  show,
		}
		a.Run()
		text := io.text()
		if got := strings.Contains(text, "tiny-code"); got != show {
			t.Errorf("ShowBanner = %v: banner printed = %v\n%s", show, got, text)
		}
		if !strings.Contains(text, i18n.T("agent.bye")) {
			t.Errorf("ShowBanner = %v: Run must end once the input closes\n%s", show, text)
		}
	}
}

func TestNewShowsBannerByDefault(t *testing.T) {
	cfg := config.Default()
	cfg.TN.Workspace = t.TempDir()
	ag, err := New(cfg, &memIO{})
	if err != nil {
		t.Fatal(err)
	}
	if !ag.ShowBanner {
		t.Error("the console keeps the banner: ShowBanner must default to true")
	}
}

func TestSlashCommandDesc(t *testing.T) {
	for _, c := range SlashCommands {
		if SlashCommandDesc(c) == "" {
			t.Errorf("%s has no description for the menu", c)
		}
	}
	for _, c := range []string{"", "/nope", "help"} {
		if got := SlashCommandDesc(c); got != "" {
			t.Errorf("SlashCommandDesc(%q) = %q, want empty", c, got)
		}
	}
}
