package secrets

import (
	"path"
	"strings"
)

var denyNames = map[string]struct{}{
	".env":       {},
	"id_rsa":     {},
	"id_ed25519": {},
}

func IsSecretLike(repoPath string) bool {
	clean := path.Clean(strings.TrimPrefix(repoPath, "./"))
	base := path.Base(clean)
	if _, ok := denyNames[base]; ok {
		return true
	}
	if strings.HasPrefix(base, ".env.") {
		return true
	}
	if strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") {
		return true
	}
	lower := strings.ToLower(clean)
	return strings.Contains(lower, "secret") || strings.Contains(lower, "private")
}
