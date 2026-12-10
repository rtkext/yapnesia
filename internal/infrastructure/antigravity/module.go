package antigravity

import (
	_ "embed"
	"os"
	"path/filepath"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/providerconfig"

	"go.uber.org/fx"
)

const BrandColor = "#8AB4F8"

//go:embed logo.png
var logoPNG []byte

// LogoSVG is the official Antigravity mark. See ../LOGO_NOTICES.txt.
const LogoSVG = `<svg width="180" height="180" viewBox="0 0 180 180" fill="none" xmlns="http://www.w3.org/2000/svg">
<path d="M144.248 149.062C151.748 154.688 162.998 150.938 152.685 140.625C121.748 110.625 128.31 28.125 89.8727 28.125C51.4352 28.125 57.9977 110.625 27.0602 140.625C15.8102 151.875 27.9977 154.688 35.4977 149.062C64.5602 129.375 62.6852 94.6875 89.8727 94.6875C117.06 94.6875 115.185 129.375 144.248 149.062Z" fill="white"/>
</svg>`

var Module = fx.Module("antigravity", fx.Provide(
	fx.Annotate(configuredDesktop,
		fx.As(new(ports.SessionRepository)),
		fx.As(new(ports.SessionTranscriptRepository)),
		fx.As(new(ports.SessionCatalogIndexSource)),
		fx.As(new(ports.SessionTranscriptIndexSource)),
		fx.ResultTags(`group:"session_repositories"`)),
	fx.Annotate(configuredCLI,
		fx.As(new(ports.SessionRepository)),
		fx.As(new(ports.SessionTranscriptRepository)),
		fx.As(new(ports.SessionCatalogIndexSource)),
		fx.As(new(ports.SessionTranscriptIndexSource)),
		fx.As(new(ports.Cmd)),
		fx.As(new(ports.SessionDeleter)),
		fx.ResultTags(`group:"session_repositories"`)),
	fx.Annotate(configuredQuota, fx.ResultTags(`group:"quota_providers"`)),
	fx.Annotate(configuredQuotaActivity, fx.ResultTags(`group:"session_repositories"`)),
	fx.Annotate(providerBrands, fx.ResultTags(`group:"agent_brands,flatten"`)),
))

func configuredQuota(runtime providerconfig.Runtime) ports.QuotaProvider {
	return ports.QuotaProvider{Source: entity.SessionSourceAntigravity, Reader: quotaRepository{binary: runtime.For(entity.SessionSourceAntigravityCLI).Executable("agy")}}
}

func configuredQuotaActivity(runtime providerconfig.Runtime) ports.SessionActivityRepository {
	activity := quotaActivity{cliHome: runtime.For(entity.SessionSourceAntigravityCLI).HistoryPath()}
	if home, err := os.UserHomeDir(); err == nil && sharedQuotaSignIn(home) {
		activity.desktopHome = runtime.For(entity.SessionSourceAntigravity).HistoryPath()
	}
	return activity
}

func providerBrands() []entity.AgentBrand {
	return []entity.AgentBrand{
		{Source: entity.SessionSourceAntigravity, Name: "Antigravity", Mark: "A", Color: BrandColor, LogoSVG: LogoSVG, LogoPNG: logoPNG},
		{Source: entity.SessionSourceAntigravityCLI, Name: "Antigravity CLI", Mark: "AC", Color: BrandColor, LogoSVG: LogoSVG, LogoPNG: logoPNG},
	}
}

func configuredDesktop(runtime providerconfig.Runtime) *Repository {
	cli := runtime.For(entity.SessionSourceAntigravityCLI)
	if cli.InvalidSessions {
		cli.SessionsPath = ""
	}
	return NewRepository(entity.SessionSourceAntigravity,
		runtime.For(entity.SessionSourceAntigravity).HistoryPath(), cli.SessionsPath)
}

func configuredCLI(runtime providerconfig.Runtime) *Repository {
	config := runtime.For(entity.SessionSourceAntigravityCLI)
	r := NewRepository(entity.SessionSourceAntigravityCLI, config.HistoryPath(), "")
	r.binary = config.Executable("agy")
	if config.OverrideSessions {
		home, err := os.UserHomeDir()
		r.customHistory = err != nil || r.home != filepath.Join(home, ".gemini", "antigravity-cli")
	}
	return r
}
