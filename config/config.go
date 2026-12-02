package config

import (
	"ass/pkg/tools"
	"git.p.rtsl.onl/backend-platform/common/logger"
	cleanenv "github.com/rtkext/rcleanenv"
	"go.uber.org/fx"
)

type Config struct {
	Logger logger.LogConfig
}

// Parts it is DI utility
type Parts struct {
	fx.Out
	Log *logger.LogConfig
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
