package entity

// ResumeCommand is a request to start a provider's interactive CLI.
type ResumeCommand struct {
	Dir        string
	Executable string
	Args       []string
	Env        []string // Provider storage overrides, in KEY=value form.
}
