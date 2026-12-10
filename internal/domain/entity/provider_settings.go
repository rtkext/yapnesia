package entity

// ProviderPaths contains only manual overrides. Empty fields use autodetection.
type ProviderPaths struct {
	Binary       string `toml:"binary,omitempty"`
	SessionsPath string `toml:"sessions_path,omitempty"`
}

type ProviderSettings map[SessionSource]ProviderPaths

type ProviderStartupSettings struct {
	Paths ProviderSettings
	Err   error
}

// ProviderInstallation reports the effective paths without depending on the CLI for history.
type ProviderInstallation struct {
	Binary, SessionsPath, Version string
	BinaryError, HistoryError     string
}

func (s SessionSource) HasProviderSettings() bool {
	switch s {
	case SessionSourceCodex, SessionSourceKimi, SessionSourceOpenCode, SessionSourceAntigravity, SessionSourceAntigravityCLI:
		return true
	default:
		return false
	}
}
