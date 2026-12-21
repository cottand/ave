package config

import (
	"net"
	"strconv"
	"strings"

	"github.com/spf13/viper"
)

type Config struct {
	Listen   Listen   `mapstructure:"listen"`
	Database Database `mapstructure:"database"`
}

type Listen struct {
	Host string `mapstructure:"host"`
	Port int    `mapstructure:"port"`
}

func (l Listen) Addr() string {
	return net.JoinHostPort(l.Host, strconv.Itoa(l.Port))
}

type Database struct {
	// Path is the SQLite database file, created on startup if missing.
	Path string `mapstructure:"path"`
}

func (d Database) DSN() string {
	return "file:" + d.Path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
}

// New returns a viper instance with defaults set, reading overrides from
// AVE_-prefixed environment variables (e.g. AVE_DATABASE_PATH).
func New() *viper.Viper {
	v := viper.New()

	v.SetDefault("listen.host", "127.0.0.1")
	v.SetDefault("listen.port", 5955)

	v.SetDefault("database.path", "ave.db")

	v.SetEnvPrefix("ave")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	return v
}

func Load(v *viper.Viper) (Config, error) {
	var c Config
	err := v.Unmarshal(&c)
	return c, err
}
