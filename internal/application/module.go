package application

import (
	"yapnesia/internal/application/usecases"

	"go.uber.org/fx"
)

var Module = fx.Module("application", usecases.Module)
