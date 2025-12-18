package operations

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/rohit-mhatre/blob-storage/internal/metadata"
	"github.com/rohit-mhatre/blob-storage/pkg/types"
	"github.com/sirupsen/logrus"
)

// BackupManager handles backup and restore operations
type BackupManager struct {
	metadataStore interface {
		ListByTenant(ctx context.Context, tenantID string, limit int) ([]*types.BlobMetadata, error)
	}
	dataDir     string
	backupDir   string
	logger      *logrus.Logger
}

// BackupConfig holds backup configuration
type BackupConfig struct {
	DataDir     string
	BackupDir   string
	Compression bool
	Retention   int // Number of backups to keep
}

// NewBackupManager creates a new backup manager
func NewBackupManager(config BackupConfig, metadataStore interface{}, logger *logrus.Logger) *BackupManager {
	return &BackupManager{
		metadataStore: metadataStore,
		dataDir:       config.DataDir,
		backupDir:     config.BackupDir,
		logger:        logger,
	}
}

// CreateBackup creates a backup of metadata and data
func (b *BackupManager) CreateBackup(ctx context.Context) (string, error) {
	timestamp := time.Now().Format("2006-01-02_15-04-05")
	backupName := fmt.Sprintf("blob-storage-backup-%s", timestamp)
	backupPath := filepath.Join(b.backupDir, backupName+".tar.gz")

	// Ensure backup directory exists
	if err := os.MkdirAll(b.backupDir, 0755); err != nil {
		return "", fmt.Errorf("failed to create backup directory: %w", err)
	}

	// Create backup file
	file, err := os.Create(backupPath)
	if err != nil {
		return "", fmt.Errorf("failed to create backup file: %w", err)
	}
	defer file.Close()

	// Create gzip writer
	var writer io.Writer = file
	if true { // Always compress for now
		gzipWriter := gzip.NewWriter(file)
		defer gzipWriter.Close()
		writer = gzipWriter
	}

	// Create tar writer
	tarWriter := tar.NewWriter(writer)
	defer tarWriter.Close()

	b.logger.Infof("Starting backup to %s", backupPath)

	// Backup metadata (this would be the BoltDB file)
	if err := b.backupMetadata(tarWriter); err != nil {
		return "", fmt.Errorf("failed to backup metadata: %w", err)
	}

	// Backup data directory
	if err := b.backupDataDirectory(tarWriter); err != nil {
		return "", fmt.Errorf("failed to backup data: %w", err)
	}

	b.logger.Infof("Backup completed successfully: %s", backupName)
	return backupName, nil
}

// backupMetadata backs up the metadata database
func (b *BackupManager) backupMetadata(tarWriter *tar.Writer) error {
	metadataFile := filepath.Join(b.dataDir, "metadata.db")

	// Check if metadata file exists
	if _, err := os.Stat(metadataFile); os.IsNotExist(err) {
		b.logger.Warn("Metadata file not found, skipping metadata backup")
		return nil
	}

	return b.addFileToTar(tarWriter, metadataFile, "metadata.db")
}

// backupDataDirectory backs up the data directory
func (b *BackupManager) backupDataDirectory(tarWriter *tar.Writer) error {
	return filepath.Walk(b.dataDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		// Skip directories and metadata files (already backed up)
		if info.IsDir() || info.Name() == "metadata.db" {
			return nil
		}

		// Get relative path for tar
		relPath, err := filepath.Rel(b.dataDir, path)
		if err != nil {
			return err
		}

		return b.addFileToTar(tarWriter, path, filepath.Join("data", relPath))
	})
}

// addFileToTar adds a file to the tar archive
func (b *BackupManager) addFileToTar(tarWriter *tar.Writer, filePath, tarPath string) error {
	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return err
	}

	header := &tar.Header{
		Name:    tarPath,
		Size:    stat.Size(),
		Mode:    int64(stat.Mode()),
		ModTime: stat.ModTime(),
	}

	if err := tarWriter.WriteHeader(header); err != nil {
		return err
	}

	_, err = io.Copy(tarWriter, file)
	return err
}

// RestoreBackup restores from a backup
func (b *BackupManager) RestoreBackup(ctx context.Context, backupName string) error {
	backupPath := filepath.Join(b.backupDir, backupName+".tar.gz")

	// Check if backup exists
	if _, err := os.Stat(backupPath); os.IsNotExist(err) {
		return fmt.Errorf("backup not found: %s", backupName)
	}

	b.logger.Infof("Starting restore from %s", backupPath)

	// Open backup file
	file, err := os.Open(backupPath)
	if err != nil {
		return fmt.Errorf("failed to open backup file: %w", err)
	}
	defer file.Close()

	// Create gzip reader
	var reader io.Reader = file
	if true { // Always compressed
		gzipReader, err := gzip.NewReader(file)
		if err != nil {
			return fmt.Errorf("failed to create gzip reader: %w", err)
		}
		defer gzipReader.Close()
		reader = gzipReader
	}

	// Create tar reader
	tarReader := tar.NewReader(reader)

	// Extract files
	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("failed to read tar header: %w", err)
		}

		// Determine target path
		var targetPath string
		if header.Name == "metadata.db" {
			targetPath = filepath.Join(b.dataDir, "metadata.db")
		} else if len(header.Name) > 5 && header.Name[:5] == "data/" {
			targetPath = filepath.Join(b.dataDir, header.Name[5:]) // Remove "data/" prefix
		} else {
			continue // Skip unknown files
		}

		// Ensure target directory exists
		if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
			return fmt.Errorf("failed to create target directory: %w", err)
		}

		// Extract file
		if err := b.extractFile(tarReader, targetPath, header); err != nil {
			return fmt.Errorf("failed to extract file %s: %w", header.Name, err)
		}
	}

	b.logger.Infof("Restore completed successfully from %s", backupName)
	return nil
}

// extractFile extracts a single file from the tar archive
func (b *BackupManager) extractFile(tarReader *tar.Reader, targetPath string, header *tar.Header) error {
	file, err := os.Create(targetPath)
	if err != nil {
		return err
	}
	defer file.Close()

	_, err = io.Copy(file, tarReader)
	if err != nil {
		return err
	}

	// Restore file permissions and modification time
	if err := os.Chmod(targetPath, os.FileMode(header.Mode)); err != nil {
		b.logger.Warnf("Failed to restore permissions for %s: %v", targetPath, err)
	}

	if err := os.Chtimes(targetPath, time.Now(), header.ModTime); err != nil {
		b.logger.Warnf("Failed to restore modification time for %s: %v", targetPath, err)
	}

	return nil
}

// ListBackups lists available backups
func (b *BackupManager) ListBackups() ([]string, error) {
	entries, err := os.ReadDir(b.backupDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, err
	}

	var backups []string
	for _, entry := range entries {
		if !entry.IsDir() && filepath.Ext(entry.Name()) == ".gz" {
			// Remove .tar.gz extension
			name := entry.Name()
			if len(name) > 7 { // ".tar.gz" = 7 chars
				backups = append(backups, name[:len(name)-7])
			}
		}
	}

	return backups, nil
}

// CleanupOldBackups removes old backups based on retention policy
func (b *BackupManager) CleanupOldBackups(retention int) error {
	if retention <= 0 {
		return nil
	}

	backups, err := b.ListBackups()
	if err != nil {
		return err
	}

	if len(backups) <= retention {
		return nil
	}

	// Sort backups by age (newest first)
	// For simplicity, assume backup names contain timestamps
	// In production, you'd parse timestamps properly
	toDelete := backups[retention:]

	for _, backup := range toDelete {
		backupPath := filepath.Join(b.backupDir, backup+".tar.gz")
		if err := os.Remove(backupPath); err != nil {
			b.logger.Warnf("Failed to remove old backup %s: %v", backup, err)
		} else {
			b.logger.Infof("Removed old backup: %s", backup)
		}
	}

	return nil
}

// GetBackupInfo returns information about a backup
func (b *BackupManager) GetBackupInfo(backupName string) (map[string]interface{}, error) {
	backupPath := filepath.Join(b.backupDir, backupName+".tar.gz")

	stat, err := os.Stat(backupPath)
	if err != nil {
		return nil, err
	}

	return map[string]interface{}{
		"name":         backupName,
		"path":         backupPath,
		"size":         stat.Size(),
		"modified":     stat.ModTime(),
		"compressed":   true,
	}, nil
}
