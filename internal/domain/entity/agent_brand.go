package entity

type AgentBrand struct {
	Source  SessionSource
	Name    string
	Mark    string
	Color   string
	LogoSVG string
	LogoPNG []byte
}
