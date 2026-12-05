package update

import "testing"

func TestUpgradeHint(t *testing.T) {
	has := func(paths ...string) func(string) bool {
		return func(p string) bool {
			for _, q := range paths {
				if p == q {
					return true
				}
			}
			return false
		}
	}
	none := has()
	const home = "/home/ana"
	installer := "curl -fsSL https://packages.chrom.ar/vora/install.sh | sh"
	tests := []struct {
		name, exe, goos, gopath string
		has                     func(string) bool
		want                    string
	}{
		{"homebrew cask", "/opt/homebrew/Caskroom/vora/0.1.1/vora", "darwin", "", none, "brew upgrade vora"},
		{"homebrew on intel", "/usr/local/Caskroom/vora/0.1.1/vora", "darwin", "", none, "brew upgrade vora"},
		{"linuxbrew", "/home/linuxbrew/.linuxbrew/Caskroom/vora/0.1.1/vora", "linux", "", none, "brew upgrade vora"},
		{"apt", "/usr/bin/vora", "linux", "", has("/usr/bin/apt-get"), "sudo apt update && sudo apt upgrade vora"},
		{"dnf", "/usr/bin/vora", "linux", "", has("/usr/bin/dnf"), "sudo dnf upgrade vora"},
		{"zypper", "/usr/bin/vora", "linux", "", has("/usr/bin/zypper"), "sudo zypper update vora"},
		{"apk or unknown", "/usr/bin/vora", "linux", "", none, "download it from https://github.com/chrom-ar/vora-cli/releases"},
		{"go install default", home + "/go/bin/vora", "linux", "", none, "go install github.com/chrom-ar/vora-cli/cmd/vora@latest"},
		{"go install GOPATH", "/opt/go/bin/vora", "linux", "/opt/go", none, "go install github.com/chrom-ar/vora-cli/cmd/vora@latest"},
		{"installer, system", "/usr/local/bin/vora", "darwin", "", none, installer},
		{"installer, user", home + "/.local/bin/vora", "linux", "", none, installer},
		{"installer, elsewhere", "/opt/tools/vora", "linux", "", none, "curl -fsSL https://packages.chrom.ar/vora/install.sh | VORA_INSTALL_DIR='/opt/tools' sh"},
		{"windows", `C:\tools\vora.exe`, "windows", "", none, "download it from https://github.com/chrom-ar/vora-cli/releases"},
		{"unknown path", "", "linux", "", none, "download it from https://github.com/chrom-ar/vora-cli/releases"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := UpgradeHint(Install{Exe: tt.exe, GOOS: tt.goos, Home: home, GOPATH: tt.gopath, Has: tt.has})
			if got != tt.want {
				t.Errorf("UpgradeHint(%q) = %q, want %q", tt.exe, got, tt.want)
			}
		})
	}
}
