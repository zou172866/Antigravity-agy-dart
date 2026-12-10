package security

import (
	"path"
	"regexp"
	"strings"

	"agy-dart/internal/pathutil"
)

var (
	safeDotenvSuffixes = []string{".example", ".sample", ".template", ".schema", ".dist", ".defaults"}
	safeDotenvStemRE   = regexp.MustCompile(`(?:^|[._-])(?:example|sample|template|schema|dist|defaults)$`)
	sshKeyBaseRE       = regexp.MustCompile(`^id_(?:rsa|ed25519|ecdsa|dsa)$`)
	sshDirKeyRE        = regexp.MustCompile(`(?:^|/)\.ssh/id_`)
	awsCredRE          = regexp.MustCompile(`(?:^|/)\.aws/credentials$`)
	kubeConfigRE       = regexp.MustCompile(`(?:^|/)\.kube/config$`)
	serviceAccountRE   = regexp.MustCompile(`^service[-_]?account.*\.json$`)
	secretsFileRE      = regexp.MustCompile(`^secrets?\.(?:ya?ml|json|toml)$`)
)

func detectSensitiveNormalized(lower string) (bool, string) {
	base := path.Base(lower)
	ext := path.Ext(base)

	if base == ".env" || strings.HasPrefix(base, ".env.") {
		for _, s := range safeDotenvSuffixes {
			if strings.HasSuffix(base, s) {
				return false, ""
			}
		}
		return true, "dotenv secrets file"
	}

	if base == ".envrc" {
		return true, "direnv secrets file (.envrc)"
	}

	if ext == ".env" {
		stem := strings.TrimSuffix(base, ".env")
		if safeDotenvStemRE.MatchString(stem) {
			return false, ""
		}
		return true, "dotenv secrets file"
	}

	switch ext {
	case ".pem", ".key", ".p12", ".pfx", ".jks", ".keystore":
		return true, "private key / keystore (" + ext + ")"
	}

	if sshKeyBaseRE.MatchString(base) || (sshDirKeyRE.MatchString(lower) && !strings.HasSuffix(base, ".pub")) {
		return true, "SSH private key"
	}

	switch base {
	case ".npmrc", ".pypirc", ".netrc", "_netrc", ".git-credentials":
		return true, "credential config (" + base + ")"
	}

	if awsCredRE.MatchString(lower) ||
		kubeConfigRE.MatchString(lower) ||
		base == "credentials.json" ||
		base == "application_default_credentials.json" ||
		serviceAccountRE.MatchString(base) ||
		secretsFileRE.MatchString(base) {
		return true, "cloud/service credential file (" + base + ")"
	}

	return false, ""
}

func DetectSensitiveFile(filePath string) (sensitive bool, reason string) {
	if filePath == "" {
		return false, ""
	}
	normalized := strings.ReplaceAll(filePath, `\`, `/`)
	if len(normalized) >= 8 && strings.EqualFold(normalized[:8], `//?/unc/`) {
		normalized = "//" + normalized[8:]
	} else if len(normalized) >= 8 && strings.EqualFold(normalized[:8], `//./unc/`) {
		normalized = "//" + normalized[8:]
	} else if strings.HasPrefix(normalized, `//?/`) || strings.HasPrefix(normalized, `//./`) {
		normalized = normalized[4:]
	}
	if len(normalized) >= 2 && ((normalized[0] >= 'a' && normalized[0] <= 'z') || (normalized[0] >= 'A' && normalized[0] <= 'Z')) && normalized[1] == ':' {
		normalized = normalized[2:]
	}

	rawLower := strings.ToLower(normalized)
	if ok, r := detectSensitiveNormalized(rawLower); ok {
		return true, r
	}

	ntfsStripped := pathutil.StripNTFS(filePath)
	if len(ntfsStripped) >= 2 && ((ntfsStripped[0] >= 'a' && ntfsStripped[0] <= 'z') || (ntfsStripped[0] >= 'A' && ntfsStripped[0] <= 'Z')) && ntfsStripped[1] == ':' {
		ntfsStripped = ntfsStripped[2:]
	}
	ntfsLower := strings.ToLower(ntfsStripped)
	if ntfsLower != rawLower {
		if ok, r := detectSensitiveNormalized(ntfsLower); ok {
			return true, r
		}
	}

	return false, ""
}

func IsSensitivePath(p string) bool {
	ok, _ := DetectSensitiveFile(p)
	return ok
}
