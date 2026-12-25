package config

import (
	"time"

	"github.com/dv-net/dv-merchant/internal/models"

	"github.com/dv-net/mx/logger"
	"github.com/dv-net/mx/ops"
)

type (
	Config struct {
		RolesModelPath      string                    `yaml:"roles_model_path" required:"true" default:"configs/rbac_model.conf"`
		RolesPoliciesPath   string                    `yaml:"roles_policies_path" required:"true" default:"configs/rbac_policies.csv"`
		App                 AppConfig                 `yaml:"app"`
		HTTP                HTTPConfig                `yaml:"http"`
		Seed                SeedConfig                `yaml:"seed"`
		Postgres            PostgresDB                `yaml:"postgres"`
		Redis               RedisDB                   `yaml:"redis"`
		Exrate              ExrateConfig              `yaml:"exrate"`
		Admin               AdminConfig               `yaml:"admin"`
		Notify              NotifyConfig              `yaml:"notify"`
		WebHook             WebHook                   `yaml:"web_hook"`
		EProxy              EProxy                    `yaml:"e_proxy"`
		Transfers           Transfers                 `yaml:"transfers"`
		Ops                 ops.Config                `yaml:"ops"`
		KeyValue            KeyValue                  `yaml:"key_value"`
		Transactions        Transactions              `yaml:"transactions"`
		Wallets             Wallets                   `yaml:"wallets"`
		ExternalStoreLimits ExternalStoreLimits       `yaml:"external_store_limits"`
		Log                 logger.Config             `yaml:"log"`
		Blockchain          Blockchain                `yaml:"blockchain"`
		Updater             Updater                   `yaml:"updater"`
		Turnstile           Turnstile                 `yaml:"turnstile"`
		AML                 AML                       `yaml:"aml"`
		Refund              Refund                    `yaml:"refund"`
		Auth                Auth                      `yaml:"auth"`
		Oauth               OAuthConfig               `yaml:"oauth"`
		NotificationGateway NotificationGatewayConfig `yaml:"notification_gateway"`
		MaliciousRequest    MaliciousRequest          `yaml:"malicious_request"`
	}

	OAuthConfig struct {
		BaseURL string `yaml:"base_url" default:"https://gw.dv.net/id" usage:"identity service base URL used to link a cloud account"`
	}

	NotificationGatewayConfig struct {
		BaseURL string `yaml:"base_url" default:"https://gw.dv.net/notifications" usage:"base URL for dv_net outbound mail; the client appends /notifications and the default already ends with that prefix" example:"https://gw.dv.net/notifications"`
	}

	MaliciousRequest struct {
		KeyPrefix            string   `yaml:"key_prefix" default:"dv-merchant"`
		OfficeIps            []string `yaml:"office_ips" usage:"exact IPs or CIDR ranges that are blocked but not banned"`
		ExcludedPathPrefixes []string `yaml:"excluded_path_prefixes" usage:"request path prefixes that skip inspection and an existing ban"`
	}

	Auth struct {
		PasswordMaxAge         time.Duration `yaml:"password_max_age" default:"8760h" usage:"force password change on login when it is older, 0 disables" example:"2160h"`
		PasswordChangeTokenTTL time.Duration `yaml:"password_change_token_ttl" default:"15m" usage:"lifetime of the restricted token to change an expired password"`
	}

	AppConfig struct {
		Profile models.AppProfile `yaml:"profile" default:"prod" validate:"oneof=dev prod demo"`
	}

	HTTPCorsConfig struct {
		Enabled        bool     `yaml:"enabled" default:"true" usage:"allows to disable cors" example:"true / false"`
		AllowedOrigins []string `yaml:"allowed_origins"`
	}

	HTTPConfig struct {
		Host               string         `yaml:"host" default:"0.0.0.0"`
		Port               string         `yaml:"port" default:"80"`
		FetchInterval      time.Duration  `yaml:"fetch_interval" env:"FETCH_INTERVAL" default:"30s"`
		ConnectTimeout     time.Duration  `yaml:"connect_timeout" env:"CONNECT_TIMEOUT" default:"5s"`
		ReadTimeout        time.Duration  `yaml:"read_timeout" env:"READ_TIMEOUT" default:"10s"`
		WriteTimeout       time.Duration  `yaml:"write_timeout" env:"WRITE_TIMEOUT" default:"10s"`
		ShutdownTimeout    time.Duration  `yaml:"shutdown_timeout" env:"SHUTDOWN_TIMEOUT" default:"25s"`
		MaxHeaderMegabytes int            `yaml:"max_header_megabytes" env:"MAX_HEADER_MEGABYTES" default:"1"`
		Cors               HTTPCorsConfig `yaml:"cors"`
		ProxyHeader        string         `yaml:"proxy_header" env:"PROXY_HEADER" usage:"header with real client ip set by reverse proxy, empty to disable" example:"X-Real-IP"`
		TrustedProxies     []string       `yaml:"trusted_proxies" usage:"ip addresses or cidr ranges of reverse proxies allowed to set proxy_header" example:"127.0.0.1, ::1"`
	}

	SeedConfig struct {
		Base string `yaml:"base" default:"seeds"`
	}

	ExrateConfig struct {
		FetchInterval time.Duration `yaml:"fetch_interval" env:"FETCH_INTERVAL" default:"1m"`
		Proxies       []string      `yaml:"proxies" example:"http://user:pass@proxy1.example.com:8080"`
		Timeout       time.Duration `yaml:"timeout" default:"10s"`
	}

	AdminConfig struct {
		BaseURL             string        `yaml:"base_url" default:"https://api.dv.net/"`
		PingVersionInterval time.Duration `yaml:"ping_version_interval" default:"1h"`
		LogStatus           bool          `yaml:"log_status" default:"false"`
	}

	NotifyConfig struct {
		Telegram NotifyTelegram `yaml:"telegram"`
	}
	NotifyTelegram struct {
		Enabled bool   `yaml:"enabled" default:"false"`
		Token   string `yaml:"token" secret:"true"`
	}

	WebHook struct {
		MaxTries             int  `yaml:"max_tries" default:"30"`
		AllowPrivateNetworks bool `yaml:"allow_private_networks" default:"false" usage:"allow webhooks to private/loopback/link-local IPs (no SSRF guard)" example:"true / false"`
	}
	Transfers struct {
		GroupSize int `yaml:"group_size" default:"5"`
	}

	KeyValue struct {
		Engine KeyValueEngine `yaml:"engine" required:"true" validate:"oneof=redis in_memory" example:"redis / in_memory" default:"redis"`
	}

	Transactions struct {
		UnconfirmedCollapseInterval time.Duration `yaml:"unconfirmed_collapse_interval" default:"30s"`
	}

	Wallets struct {
		UpdateBalancesInterval      time.Duration `yaml:"update_balances_interval" default:"2s"`
		UpdateTronResourcesInterval time.Duration `yaml:"update_tron_resources_interval" default:"1h"`
	}

	ExternalStoreLimits struct {
		Enabled                bool          `yaml:"enabled" default:"false"`
		RateLimitInterval      time.Duration `yaml:"rate_limit_interval" default:"24h"`
		MaxRequestsPerInterval int64         `yaml:"max_requests_per_interval" default:"3"`
	}

	Turnstile struct {
		Enabled bool   `yaml:"enabled" default:"false"`
		Secret  string `yaml:"secret"`
		SiteKey string `yaml:"site_key"`
		BaseURL string `yaml:"base_url" default:"https://challenges.cloudflare.com"`
	}

	AML struct {
		CheckInterval time.Duration `yaml:"check_interval" default:"2m"`
		CheckTimeout  time.Duration `yaml:"check_timeout" default:"30s"`
		MaxAttempts   int32         `yaml:"max_attempts" default:"5"`

		BitOK   BitOK   `yaml:"bit_ok" required:"true"`
		AMLBot  AMLBot  `yaml:"aml_bot" required:"true"`
		CoinKyt CoinKyt `yaml:"coin_kyt" required:"true"`
	}

	Refund struct {
		StorageDays int32 `yaml:"storage_days" default:"90" validate:"min=1" usage:"days to refund a blocked deposit, the payer is reminded daily"`
	}

	BitOK struct {
		Enabled bool   `yaml:"enabled" default:"true"`
		BaseURL string `yaml:"base_url" default:"https://kyt-api.bitok.org/"`
	}

	AMLBot struct {
		Enabled bool   `yaml:"enabled" default:"true"`
		BaseURL string `yaml:"base_url" default:"https://extrnlapiendpoint.silencatech.com/"`
	}

	CoinKyt struct {
		Enabled bool   `yaml:"enabled" default:"true"`
		BaseURL string `yaml:"base_url" default:"https://explorer.coinkyt.com/openapi/"`
	}
)

type KeyValueEngine string

const (
	KeyValueEngineInMemory KeyValueEngine = "in_memory"
	KeyValueEngineRedis    KeyValueEngine = "redis"
)

type GrpcConfig struct {
	Name string `default:"connectrpc-client" validate:"required" example:"backend-connectrpc-client"`
	Addr string `default:"https://explorer-proxy.dv.net" validate:"required" usage:"connectrpc server address" example:"localhost:9000"`
}

type EProxy struct {
	GRPC GrpcConfig `yaml:"grpc"`
}
