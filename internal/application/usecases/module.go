package usecases

import "go.uber.org/fx"

var Module = fx.Module("usecases",
	fx.Provide(
		NewSettingsUseCase,
		NewQuotaGetterUseCase,
		fx.Annotate(NewSessionGetterUseCase, fx.ParamTags(`group:"session_repositories"`)),
		fx.Annotate(NewSessionInspectorUseCase, fx.ParamTags(`group:"session_repositories"`)),
		fx.Annotate(NewSessionSearchUseCase, fx.ParamTags(`group:"session_repositories"`)),
	),
)
