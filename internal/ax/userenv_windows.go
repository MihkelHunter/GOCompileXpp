package ax

import (
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// userEnv reads a saved user environment variable (HKCU\Environment).
func userEnv(name string) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	if err != nil {
		return ""
	}
	return expandPercentVars(v)
}

// expandPercentVars expands %VAR% like Windows does for REG_EXPAND_SZ values; unknown
// variables are left as they are.
func expandPercentVars(s string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '%')
		if i < 0 {
			break
		}
		j := strings.IndexByte(s[i+1:], '%')
		if j < 0 {
			break
		}
		name := s[i+1 : i+1+j]
		if v, ok := os.LookupEnv(name); ok && name != "" {
			b.WriteString(s[:i] + v)
		} else {
			b.WriteString(s[:i+1+j])
			s = s[i+1+j:] // keep the closing % as a possible opener
			continue
		}
		s = s[i+2+j:]
	}
	b.WriteString(s)
	return b.String()
}
