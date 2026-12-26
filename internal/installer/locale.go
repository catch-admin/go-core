package installer

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

func installLocale(override string) string {
	if override == "" {
		override = systemLanguage()
	}
	base, _, _ := strings.Cut(strings.TrimSpace(override), ".")
	base, _, _ = strings.Cut(strings.ReplaceAll(base, "_", "-"), "-")
	if strings.EqualFold(base, "zh") {
		return "zh-CN"
	}
	return "en"
}

func systemLanguage() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	switch runtime.GOOS {
	case "darwin":
		// The terminal's LANG can differ from the user's preferred UI language.
		out, err := exec.CommandContext(ctx, "/usr/bin/defaults", "read", "-g", "AppleLanguages").Output()
		if err == nil {
			first, _, _ := strings.Cut(string(out), ",")
			if first = strings.Trim(first, "()\" \t\r\n"); first != "" {
				return first
			}
		}
	case "windows":
		out, err := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "[System.Globalization.CultureInfo]::CurrentUICulture.Name").Output()
		if err == nil && len(out) > 0 {
			return strings.TrimSpace(string(out))
		}
	}
	return cmp.Or(os.Getenv("LC_ALL"), os.Getenv("LC_MESSAGES"), os.Getenv("LANG"))
}
