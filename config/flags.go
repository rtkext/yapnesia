package config

// AppID names application-owned files independently of linker overrides.
const AppID = "yapnesia"

var environment = "prod"
var version = "dev"
var name = AppID
var usage = "Browse and search local coding-agent sessions"

func AppEnvironment() string {
	return environment
}

func AppVersion() string {
	return version
}

func AppName() string {
	return name
}

func AppUsage() string {
	return usage
}
