//go:build !windows

package ax

func userEnv(string) string { return "" }
