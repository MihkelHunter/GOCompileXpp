package ax

import "os"

// Setting names (environment variables).
const (
	EnvConfig = "XPPC_AX_CONFIG"
	EnvRunner = "XPPC_AX_RUNNER"
	EnvLogDir = "XPPC_AX_LOGDIR"
	EnvAx32   = "XPPC_AX32"
)

// lookupEnv is replaced in tests.
var lookupEnv = func(name string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	// Processes started before the variable was saved don't see it; read the saved user value.
	return userEnv(name)
}

// setting returns value, else the environment variable, else def.
func setting(value, name, def string) string {
	if value != "" {
		return value
	}
	if v := lookupEnv(name); v != "" {
		return v
	}
	return def
}
