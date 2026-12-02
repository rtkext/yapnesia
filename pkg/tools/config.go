package tools

import cleanenv "github.com/rtkext/rcleanenv"

type Finalizable interface {
	Finalize() error
}

type Unpackable[T any] interface {
	Unpack() (T, error)
}

func ConfigLoadStandalone[T any]() (*T, error) {
	cfg := new(T)

	if err := cleanenv.ReadEnv(cfg); err != nil {
		return nil, err
	}

	if fin, ok := any(cfg).(interface{ Finalize() error }); ok {
		if err := fin.Finalize(); err != nil {
			return nil, err
		}
	}

	return cfg, nil
}

func ConfigLoad[T any, P any](build func(*T) (P, error)) (P, error) {
	cfg, err := ConfigLoadStandalone[T]()
	if err != nil {
		var zero P
		return zero, err
	}

	if unpackable, ok := any(cfg).(interface{ Unpack() error }); ok {
		if err := unpackable.Unpack(); err != nil {
			var zero P
			return zero, err
		}
	}

	return build(cfg)
}
