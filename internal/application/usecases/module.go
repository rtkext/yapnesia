package usecases

import "go.uber.org/fx"

var Module = fx.Module("usecases",
	fx.Provide(
		NewSettingsUseCase,
		NewProviderSettingsUseCase,
		fx.Annotate(NewSessionIndexUseCase, fx.ParamTags("", `group:"session_repositories"`, `group:"session_repositories"`, `group:"session_repositories"`)),
		fx.Annotate(NewResumeUseCase, fx.ParamTags(`group:"session_repositories"`)),
		fx.Annotate(NewDeleteSessionUseCase, fx.ParamTags(`group:"session_repositories"`)),
		fx.Annotate(NewTokenUsageUseCase, fx.ParamTags(`group:"session_repositories"`)),
		NewPreviewLinkUseCase,
		fx.Annotate(NewSessionUsageUseCase, fx.ParamTags(`group:"session_repositories"`)),
		fx.Annotate(NewSessionActivityUseCase, fx.ParamTags(`group:"session_repositories"`)),
		fx.Annotate(NewSessionGetterUseCase, fx.ParamTags(`group:"session_repositories"`)),
		fx.Annotate(NewSessionInspectorUseCase, fx.ParamTags(`group:"session_repositories"`)),
		fx.Annotate(NewSessionSearchUseCase, fx.ParamTags(`group:"session_repositories"`)),
	),
)
