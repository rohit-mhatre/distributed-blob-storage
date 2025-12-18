package security

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io/ioutil"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/sirupsen/logrus"
)

// CertificateManager manages TLS certificates for mTLS
type CertificateManager struct {
	caCert      *x509.Certificate
	caKey       *rsa.PrivateKey
	cert        *x509.Certificate
	key         *rsa.PrivateKey
	certDir     string
	nodeID      string
	logger      *logrus.Logger
}

// NewCertificateManager creates a new certificate manager
func NewCertificateManager(certDir, nodeID string, logger *logrus.Logger) (*CertificateManager, error) {
	cm := &CertificateManager{
		certDir: certDir,
		nodeID:  nodeID,
		logger:  logger,
	}

	// Ensure cert directory exists
	if err := os.MkdirAll(certDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create cert directory: %w", err)
	}

	// Load or generate CA certificate
	if err := cm.loadOrGenerateCA(); err != nil {
		return nil, fmt.Errorf("failed to load/generate CA: %w", err)
	}

	// Load or generate node certificate
	if err := cm.loadOrGenerateNodeCert(); err != nil {
		return nil, fmt.Errorf("failed to load/generate node cert: %w", err)
	}

	return cm, nil
}

// loadOrGenerateCA loads CA certificate or generates a new one
func (cm *CertificateManager) loadOrGenerateCA() error {
	caCertPath := filepath.Join(cm.certDir, "ca.crt")
	caKeyPath := filepath.Join(cm.certDir, "ca.key")

	// Try to load existing CA
	if cert, key, err := cm.loadCertPair(caCertPath, caKeyPath); err == nil {
		cm.caCert = cert
		cm.caKey = key
		cm.logger.Infof("Loaded existing CA certificate from %s", cm.certDir)
		return nil
	}

	// Generate new CA
	cm.logger.Infof("Generating new CA certificate...")

	// Generate CA private key
	caKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return fmt.Errorf("failed to generate CA key: %w", err)
	}

	// Create CA certificate template
	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			Organization:  []string{"Blob Storage CA"},
			Country:       []string{"US"},
			Province:      []string{""},
			Locality:      []string{""},
			StreetAddress: []string{""},
			PostalCode:    []string{""},
			CommonName:    "Blob Storage CA",
		},
		NotBefore:             time.Now(),
		NotAfter:              time.Now().AddDate(10, 0, 0), // Valid for 10 years
		IsCA:                  true,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
	}

	// Self-sign CA certificate
	caCertDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		return fmt.Errorf("failed to create CA certificate: %w", err)
	}

	caCert, err := x509.ParseCertificate(caCertDER)
	if err != nil {
		return fmt.Errorf("failed to parse CA certificate: %w", err)
	}

	// Save CA certificate and key
	if err := cm.saveCertPair(caCertPath, caKeyPath, caCert, caKey); err != nil {
		return fmt.Errorf("failed to save CA certificate: %w", err)
	}

	cm.caCert = caCert
	cm.caKey = caKey

	cm.logger.Infof("Generated new CA certificate: %s", caCertPath)
	return nil
}

// loadOrGenerateNodeCert loads node certificate or generates a new one
func (cm *CertificateManager) loadOrGenerateNodeCert() error {
	certPath := filepath.Join(cm.certDir, fmt.Sprintf("%s.crt", cm.nodeID))
	keyPath := filepath.Join(cm.certDir, fmt.Sprintf("%s.key", cm.nodeID))

	// Try to load existing certificate
	if cert, key, err := cm.loadCertPair(certPath, keyPath); err == nil {
		cm.cert = cert
		cm.key = key
		cm.logger.Infof("Loaded existing node certificate for %s from %s", cm.nodeID, cm.certDir)
		return nil
	}

	// Generate new node certificate
	cm.logger.Infof("Generating new node certificate for %s...", cm.nodeID)

	// Generate node private key
	nodeKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return fmt.Errorf("failed to generate node key: %w", err)
	}

	// Create node certificate template
	nodeTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().Unix()),
		Subject: pkix.Name{
			Organization:  []string{"Blob Storage"},
			Country:       []string{"US"},
			CommonName:    cm.nodeID,
		},
		NotBefore:    time.Now(),
		NotAfter:     time.Now().AddDate(1, 0, 0), // Valid for 1 year
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
		DNSNames:     []string{cm.nodeID, "localhost"},
	}

	// Sign node certificate with CA
	nodeCertDER, err := x509.CreateCertificate(rand.Reader, nodeTemplate, cm.caCert, &nodeKey.PublicKey, cm.caKey)
	if err != nil {
		return fmt.Errorf("failed to create node certificate: %w", err)
	}

	nodeCert, err := x509.ParseCertificate(nodeCertDER)
	if err != nil {
		return fmt.Errorf("failed to parse node certificate: %w", err)
	}

	// Save node certificate and key
	if err := cm.saveCertPair(certPath, keyPath, nodeCert, nodeKey); err != nil {
		return fmt.Errorf("failed to save node certificate: %w", err)
	}

	cm.cert = nodeCert
	cm.key = nodeKey

	cm.logger.Infof("Generated new node certificate: %s", certPath)
	return nil
}

// loadCertPair loads a certificate and key pair from files
func (cm *CertificateManager) loadCertPair(certPath, keyPath string) (*x509.Certificate, *rsa.PrivateKey, error) {
	// Load certificate
	certPEM, err := ioutil.ReadFile(certPath)
	if err != nil {
		return nil, nil, err
	}

	block, _ := pem.Decode(certPEM)
	if block == nil {
		return nil, nil, fmt.Errorf("failed to decode certificate PEM")
	}

	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to parse certificate: %w", err)
	}

	// Load key
	keyPEM, err := ioutil.ReadFile(keyPath)
	if err != nil {
		return nil, nil, err
	}

	block, _ = pem.Decode(keyPEM)
	if block == nil {
		return nil, nil, fmt.Errorf("failed to decode key PEM")
	}

	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		// Try PKCS8 format
		privKey, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to parse key: %w", err)
		}
		rsaKey, ok := privKey.(*rsa.PrivateKey)
		if !ok {
			return nil, nil, fmt.Errorf("key is not RSA")
		}
		key = rsaKey
	}

	return cert, key, nil
}

// saveCertPair saves a certificate and key pair to files
func (cm *CertificateManager) saveCertPair(certPath, keyPath string, cert *x509.Certificate, key *rsa.PrivateKey) error {
	// Save certificate
	certPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: cert.Raw,
	})

	if err := ioutil.WriteFile(certPath, certPEM, 0644); err != nil {
		return fmt.Errorf("failed to write certificate: %w", err)
	}

	// Save key
	keyPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	})

	if err := ioutil.WriteFile(keyPath, keyPEM, 0600); err != nil {
		return fmt.Errorf("failed to write key: %w", err)
	}

	return nil
}

// GetServerTLSConfig returns TLS config for server (mTLS)
func (cm *CertificateManager) GetServerTLSConfig() (*tls.Config, error) {
	certPool := x509.NewCertPool()
	certPool.AddCert(cm.caCert)

	tlsCert := tls.Certificate{
		Certificate: [][]byte{cm.cert.Raw},
		PrivateKey:  cm.key,
	}

	return &tls.Config{
		Certificates: []tls.Certificate{tlsCert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    certPool,
		MinVersion:   tls.VersionTLS13,
	}, nil
}

// GetClientTLSConfig returns TLS config for client (mTLS)
func (cm *CertificateManager) GetClientTLSConfig() (*tls.Config, error) {
	certPool := x509.NewCertPool()
	certPool.AddCert(cm.caCert)

	tlsCert := tls.Certificate{
		Certificate: [][]byte{cm.cert.Raw},
		PrivateKey:  cm.key,
	}

	return &tls.Config{
		Certificates: []tls.Certificate{tlsCert},
		RootCAs:      certPool,
		MinVersion:   tls.VersionTLS13,
	}, nil
}

// GetCACert returns the CA certificate
func (cm *CertificateManager) GetCACert() *x509.Certificate {
	return cm.caCert
}

// RotateCertificate generates a new node certificate
func (cm *CertificateManager) RotateCertificate() error {
	cm.logger.Infof("Rotating certificate for node %s...", cm.nodeID)
	return cm.loadOrGenerateNodeCert()
}

