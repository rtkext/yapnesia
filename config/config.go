package config

import (
	"yapnesia/pkg/tools"

	cleanenv "github.com/rtkext/rcleanenv"
	"go.uber.org/fx"
)

type LogConfig struct {
	LogLevel        string `env:"LOG_LEVEL" env-default:"info" env-description:"Log level (debug, info, warn, error)"`
	LogEncoding     string `env:"LOG_ENCODING" env-default:"json" env-description:"Log encoding (json, console)"`
	LogTimeEncoding string `env:"LOG_TIME_ENCODING" env-default:"RFC3339" env-description:"Log time encoding"`
	LogOutputPath   string `env:"LOG_OUTPUT_PATH" env-default:"stdout" env-description:"Log output path"`
	IsDevelopment   bool
}

type Config struct {
	Logger LogConfig
}

// Parts it is DI utility
type Parts struct {
	fx.Out
	Log *LogConfig
}

func (c *Config) Unpack() (Parts, error) {
	if err := c.Finalize(); err != nil {
		return Parts{}, err
	}
	return Parts{
		Log: &c.Logger,
	}, nil
}

func (c *Config) Finalize() error {
	isDevel := c.IsDevelopment()
	c.Logger.IsDevelopment = isDevel
	return nil
}

// LoadStandalone method to retrieve config without DI unwrapping
func LoadStandalone() (*Config, error) {
	return tools.ConfigLoadStandalone[Config]()
}

// Load method to retrieve a config with DI unwrap interface
func Load() (Parts, error) {
	parts, err := tools.ConfigLoad[Config](func(c *Config) (Parts, error) {
		return c.Unpack()
	})
	return parts, err
}

// IsProduction returns true if app is running in production environment
func (c *Config) IsProduction() bool {
	ae := AppEnvironment()
	return ae == "production" || ae == "prod"
}

// IsDevelopment returns true if app is running in development environment
func (c *Config) IsDevelopment() bool {
	ae := AppEnvironment()
	return ae == "development" || ae == "dev"
}

// GetDescription returns human-readable documentation of all environment variables
func GetDescription() (string, error) {
	var cfg Config
	header := "Environment Variables Documentation"
	return cleanenv.GetDescription(&cfg, &header)
}
