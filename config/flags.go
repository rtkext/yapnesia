//go:build !obfuscate

package config

var environment = "prod"
var version = "dev"
var name = "ass"
var usage = "Agent Session"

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
