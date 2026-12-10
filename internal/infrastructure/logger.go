package infrastructure

import (
	"strings"

	"yapnesia/config"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func newLogger(settings *config.LogConfig) (*zap.Logger, error) {
	rawLevel := strings.ToLower(settings.LogLevel)
	if rawLevel == "warning" {
		rawLevel = "warn"
	}
	level, err := zapcore.ParseLevel(rawLevel)
	if err != nil {
		level = zap.InfoLevel
	}

	encoder := zap.NewProductionEncoderConfig()
	encoder.StacktraceKey = "stack"
	encoder.EncodeTime = zapcore.RFC3339TimeEncoder
	if settings.LogTimeEncoding == "RFC3339Nano" {
		encoder.EncodeTime = zapcore.RFC3339NanoTimeEncoder
	}
	if settings.IsDevelopment {
		encoder.EncodeLevel = zapcore.CapitalColorLevelEncoder
	}

	return (zap.Config{
		Level:            zap.NewAtomicLevelAt(level),
		Development:      settings.IsDevelopment,
		Encoding:         settings.LogEncoding,
		EncoderConfig:    encoder,
		OutputPaths:      []string{settings.LogOutputPath},
		ErrorOutputPaths: []string{"stderr"},
	}).Build(zap.AddCallerSkip(1), zap.AddStacktrace(zap.ErrorLevel))
}
