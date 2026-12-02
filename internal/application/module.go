package application

import (
	"ass/internal/application/usecases"

	"go.uber.org/fx"
)

var Module = fx.Module("application", usecases.Module)
