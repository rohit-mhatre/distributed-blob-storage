package utils

import (
	"fmt"
	"os"
	"strconv"

	"gopkg.in/yaml.v3"
)

// Config holds all configuration for the blob storage system
type Config struct {
	Server       ServerConfig       `yaml:"server"`
	Storage      StorageConfig      `yaml:"storage"`
	Observability ObservabilityConfig `yaml:"observability"`
	Replication  ReplicationConfig  `yaml:"replication"`
	Membership   MembershipConfig   `yaml:"membership"`
	Security     SecurityConfig     `yaml:"security"`
}

type ServerConfig struct {
	Port    int           `yaml:"port"`
	TLS     TLSConfig     `yaml:"tls"`
}

type TLSConfig struct {
	Enabled   bool   `yaml:"enabled"`
	CertFile  string `yaml:"certFile"`
	KeyFile   string `yaml:"keyFile"`
}

type StorageConfig struct {
	DataDir       string      `yaml:"dataDir"`
	TempDir       string      `yaml:"tempDir"`
	WriteBufferMB int         `yaml:"writeBufferMB"`
	Tiering       TieringConfig `yaml:"tiering"`
}

type TieringConfig struct {
	HotMaxGB    int    `yaml:"hotMaxGB"`
	ColdBackend string `yaml:"coldBackend"`
}

type ObservabilityConfig struct {
	LogLevel    string       `yaml:"logLevel"`
	MetricsPort int          `yaml:"metricsPort"`
	Tracing     TracingConfig `yaml:"tracing"`
}

type TracingConfig struct {
	Exporter    string  `yaml:"exporter"`
	SampleRatio float64 `yaml:"sampleRatio"`
}

type ReplicationConfig struct {
	Factor      int `yaml:"factor"`
	QuorumWrites int `yaml:"quorumWrites"`
	QuorumReads  int `yaml:"quorumReads"`
}

type MembershipConfig struct {
	BindAddr string   `yaml:"bindAddr"`
	BindPort int      `yaml:"bindPort"`
	Peers    []string `yaml:"peers"`
}

type SecurityConfig struct {
	EnableServerSideEncryption bool   `yaml:"enableServerSideEncryption"`
	KMSEndpoint                string `yaml:"kmsEndpoint"`
	KMSProvider                string `yaml:"kmsProvider"` // "mock", "vault", "aws"
	EncryptionAlgorithm        string `yaml:"encryptionAlgorithm"` // "AES256-GCM"
	KeyRotationInterval        string `yaml:"keyRotationInterval"` // e.g., "30d"
}

// LoadConfig loads configuration from YAML file and environment variables
func LoadConfig(configPath string) (*Config, error) {
	// Start with defaults
	config := &Config{
		Server: ServerConfig{
			Port: 8080,
			TLS: TLSConfig{
				Enabled: false,
			},
		},
		Storage: StorageConfig{
			DataDir:       "./data",
			TempDir:       "./tmp",
			WriteBufferMB: 32,
			Tiering: TieringConfig{
				HotMaxGB:    256,
				ColdBackend: "s3://my-bucket",
			},
		},
		Observability: ObservabilityConfig{
			LogLevel:    "info",
			MetricsPort: 9090,
			Tracing: TracingConfig{
				Exporter:    "stdout",
				SampleRatio: 0.05,
			},
		},
		Replication: ReplicationConfig{
			Factor:      3,
			QuorumWrites: 2,
			QuorumReads:  2,
		},
		Membership: MembershipConfig{
			BindAddr: "0.0.0.0",
			BindPort: 7946,
			Peers:    []string{},
		},
		Security: SecurityConfig{
			EnableServerSideEncryption: true,
			KMSEndpoint:                "http://localhost:8200",
			KMSProvider:                "mock",
			EncryptionAlgorithm:        "AES256-GCM",
			KeyRotationInterval:        "30d",
		},
	}

	// Load from YAML file if it exists
	if configPath != "" {
		file, err := os.Open(configPath)
		if err == nil {
			defer file.Close()
			decoder := yaml.NewDecoder(file)
			if err := decoder.Decode(config); err != nil {
				return nil, fmt.Errorf("failed to decode config file: %w", err)
			}
		}
	}

	// Override with environment variables
	config.overrideFromEnv()

	return config, nil
}

// overrideFromEnv overrides config values with environment variables
func (c *Config) overrideFromEnv() {
	if port := os.Getenv("BLOB_STORAGE_PORT"); port != "" {
		if p, err := strconv.Atoi(port); err == nil {
			c.Server.Port = p
		}
	}
	if dataDir := os.Getenv("BLOB_STORAGE_DATA_DIR"); dataDir != "" {
		c.Storage.DataDir = dataDir
	}
	if logLevel := os.Getenv("BLOB_STORAGE_LOG_LEVEL"); logLevel != "" {
		c.Observability.LogLevel = logLevel
	}
	if tlsEnabled := os.Getenv("BLOB_STORAGE_TLS_ENABLED"); tlsEnabled != "" {
		if enabled, err := strconv.ParseBool(tlsEnabled); err == nil {
			c.Server.TLS.Enabled = enabled
		}
	}
	if certFile := os.Getenv("BLOB_STORAGE_TLS_CERT_FILE"); certFile != "" {
		c.Server.TLS.CertFile = certFile
	}
	if keyFile := os.Getenv("BLOB_STORAGE_TLS_KEY_FILE"); keyFile != "" {
		c.Server.TLS.KeyFile = keyFile
	}
}
