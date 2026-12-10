package opencode

import (
	_ "embed"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/providerconfig"

	"go.uber.org/fx"
)

const BrandColor = "#E8A85C"

//go:embed logo.png
var logoPNG []byte

// LogoSVG is the OpenCode mark used by Agent Sessions. See ../LOGO_NOTICES.txt.
const LogoSVG = `<svg fill="currentColor" fill-rule="evenodd" height="1em" style="flex:none;line-height:1" viewBox="0 0 24 24" width="1em" xmlns="http://www.w3.org/2000/svg"><title>opencode</title><path d="M16 6H8v12h8V6zm4 16H4V2h16v20z"></path></svg>`

var Module = fx.Module("opencode", fx.Provide(
	fx.Annotate(configuredSessions,
		fx.As(new(ports.SessionRepository)),
		fx.As(new(ports.Cmd)),
		fx.As(new(ports.SessionDeleter)),
		fx.As(new(ports.SessionTranscriptRepository)),
		fx.As(new(ports.SessionActivityRepository)),
		fx.As(new(ports.SessionUsageRepository)),
		fx.As(new(ports.TokenUsageRepository)),
		fx.As(new(ports.SessionCatalogIndexSource)),
		fx.As(new(ports.SessionTranscriptIndexSource)),
		fx.As(new(ports.SessionTokenUsageIndexSource)),
		fx.ResultTags(`group:"session_repositories"`)),
	fx.Annotate(brand, fx.ResultTags(`group:"agent_brands"`)),
))

func brand() entity.AgentBrand {
	return entity.AgentBrand{Source: entity.SessionSourceOpenCode, Name: "OpenCode", Mark: "O", Color: BrandColor, LogoSVG: LogoSVG, LogoPNG: logoPNG}
}

func configuredSessions(runtime providerconfig.Runtime) *SessionRepository {
	config := runtime.For(entity.SessionSourceOpenCode)
	database := config.DatabasePath
	if config.InvalidSessions {
		database = config.HistoryPath()
	}
	return &SessionRepository{
		path: database, legacyRoot: config.LegacyPath, binary: config.Executable("opencode"),
		dataHome: config.DataHome, overrideSessions: config.OverrideSessions,
	}
}
