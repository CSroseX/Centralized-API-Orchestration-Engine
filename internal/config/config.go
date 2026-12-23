// Package config reads and checks the gateway's settings.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Config holds all settings. See the README for what each variable does.
type Config struct {
	Port            string
	Redis           *redis.Options
	UserServiceURL  *url.URL
	OrderServiceURL *url.URL
	MetricsUsername string
	MetricsPassword string        // empty disables /metrics
	AdminToken      string        // empty disables the admin endpoints
	UpstreamTimeout time.Duration // how long a backend may take to start answering
	MaxBodyBytes    int64
	RatePerMinute   int  // per tenant
	RateBurst       int  // requests a tenant may send at once
	DemoMode        bool // let anonymous visitors start short chaos bursts
}

// Load reads settings through getenv, normally os.Getenv. It reports every
// problem at once. Errors name the variable but never repeat its value,
// because values can hold credentials.
func Load(getenv func(string) string) (Config, error) {
	l := loader{getenv: getenv}
	cfg := Config{
		Port:            l.str("PORT", "8080"),
		Redis:           l.redis("REDIS_URL", "localhost:6379"),
		UserServiceURL:  l.httpURL("USER_SERVICE_URL", "http://localhost:9001"),
		OrderServiceURL: l.httpURL("ORDER_SERVICE_URL", "http://localhost:9002"),
		MetricsUsername: l.str("METRICS_USERNAME", "grafana"),
		MetricsPassword: getenv("METRICS_PASSWORD"),
		AdminToken:      getenv("ADMIN_TOKEN"),
		UpstreamTimeout: l.duration("UPSTREAM_TIMEOUT", 10*time.Second),
		MaxBodyBytes:    int64(l.positiveInt("MAX_BODY_BYTES", 10<<20)),
		DemoMode:        l.boolean("DEMO_MODE"),
	}
	cfg.RatePerMinute = l.positiveInt("RATE_LIMIT_PER_MINUTE", 100)
	cfg.RateBurst = l.positiveInt("RATE_LIMIT_BURST", cfg.RatePerMinute)
	if port, err := strconv.Atoi(cfg.Port); err != nil || port < 1 || port > 65535 {
		l.fail("PORT", "must be a number from 1 to 65535")
	}
	return cfg, errors.Join(l.errs...)
}

type loader struct {
	getenv func(string) string
	errs   []error
}

func (l *loader) fail(name, problem string) {
	l.errs = append(l.errs, fmt.Errorf("%s %s", name, problem))
}

func (l *loader) str(name, fallback string) string {
	if v := l.getenv(name); v != "" {
		return v
	}
	return fallback
}

func (l *loader) boolean(name string) bool {
	v, err := strconv.ParseBool(l.str(name, "false"))
	if err != nil {
		l.fail(name, "must be true or false")
	}
	return v
}

func (l *loader) duration(name string, fallback time.Duration) time.Duration {
	d, err := time.ParseDuration(l.str(name, fallback.String()))
	if err != nil || d <= 0 {
		l.fail(name, "must be a positive duration such as 500ms or 2s")
		return fallback
	}
	return d
}

func (l *loader) positiveInt(name string, fallback int) int {
	n, err := strconv.Atoi(l.str(name, strconv.Itoa(fallback)))
	if err != nil || n < 1 {
		l.fail(name, "must be a whole number above 0")
		return fallback
	}
	return n
}

func (l *loader) httpURL(name, fallback string) *url.URL {
	u, err := url.Parse(l.str(name, fallback))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		l.fail(name, "must be a URL such as http://users.internal:9001")
		return nil
	}
	return u
}

// redis accepts host:port, redis:// and rediss:// (TLS).
func (l *loader) redis(name, fallback string) *redis.Options {
	timeout := l.duration("REDIS_TIMEOUT", time.Second)
	v := l.str(name, fallback)
	if !strings.Contains(v, "://") {
		v = "redis://" + v
	}
	options, err := redis.ParseURL(v)
	if err != nil {
		l.fail(name, "must be host:port, redis://... or rediss://...")
		return nil
	}
	// Every request waits for Redis, so give up quickly when it is down. The
	// client's defaults retry for more than 8 seconds.
	options.DialTimeout = timeout
	options.ReadTimeout = timeout
	options.WriteTimeout = timeout
	options.PoolTimeout = timeout
	options.ContextTimeoutEnabled = true
	options.DialerRetries = 1
	options.MaxRetries = 1
	return options
}
