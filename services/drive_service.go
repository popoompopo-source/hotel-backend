package services

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"

	"golang.org/x/oauth2/google"
	"google.golang.org/api/drive/v3"
	"google.golang.org/api/option"
)

type DriveService struct {
	svc          *drive.Service
	rootFolderID string
}

var driveOnce sync.Once
var driveSvc *DriveService
var driveSvcErr error

func driveConfigOK() bool {
	root := strings.TrimSpace(os.Getenv("GOOGLE_DRIVE_ROOT_FOLDER_ID"))
	credJSON := strings.TrimSpace(os.Getenv("GOOGLE_SERVICE_ACCOUNT_JSON"))
	return root != "" && credJSON != ""
}

func getDriveService() (*DriveService, error) {
	driveOnce.Do(func() {
		driveSvc, driveSvcErr = newDriveServiceFromEnv()
	})
	return driveSvc, driveSvcErr
}

func newDriveServiceFromEnv() (*DriveService, error) {
	ctx := context.Background()

	root := strings.TrimSpace(os.Getenv("GOOGLE_DRIVE_ROOT_FOLDER_ID"))
	if root == "" {
		return nil, fmt.Errorf("missing env GOOGLE_DRIVE_ROOT_FOLDER_ID")
	}

	credJSON := strings.TrimSpace(os.Getenv("GOOGLE_SERVICE_ACCOUNT_JSON"))
	if credJSON == "" {
		return nil, fmt.Errorf("missing env GOOGLE_SERVICE_ACCOUNT_JSON")
	}

	cfg, err := google.JWTConfigFromJSON([]byte(credJSON), drive.DriveScope)
	if err != nil {
		return nil, fmt.Errorf("JWTConfigFromJSON: %w", err)
	}

	client := cfg.Client(ctx)
	svc, err := drive.NewService(ctx, option.WithHTTPClient(client))
	if err != nil {
		return nil, fmt.Errorf("drive.NewService: %w", err)
	}

	return &DriveService{svc: svc, rootFolderID: root}, nil
}

func (d *DriveService) RootFolderID() string { return d.rootFolderID }

func sanitizeName(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, " ", "_")
	re := regexp.MustCompile(`[\\/:*?"<>|]`)
	s = re.ReplaceAllString(s, "_")
	if s == "" {
		return "unknown"
	}
	return s
}

func (d *DriveService) EnsureFolder(name string, parentID string) (string, string, error) {
	name = sanitizeName(name)
	q := fmt.Sprintf(
		"mimeType='application/vnd.google-apps.folder' and name='%s' and '%s' in parents and trashed=false",
		strings.ReplaceAll(name, "'", "\\'"),
		parentID,
	)

	res, err := d.svc.Files.List().Q(q).Fields("files(id,name)").PageSize(1).Do()
	if err != nil {
		return "", "", fmt.Errorf("list folder: %w", err)
	}
	if len(res.Files) > 0 {
		id := res.Files[0].Id
		return id, "https://drive.google.com/drive/folders/" + id, nil
	}

	f := &drive.File{
		Name:     name,
		MimeType: "application/vnd.google-apps.folder",
		Parents:  []string{parentID},
	}
	created, err := d.svc.Files.Create(f).Fields("id").Do()
	if err != nil {
		return "", "", fmt.Errorf("create folder: %w", err)
	}
	id := created.Id
	return id, "https://drive.google.com/drive/folders/" + id, nil
}

func (d *DriveService) UploadBytes(parentID, filename, mimeType string, data []byte) (string, string, error) {
	gf := &drive.File{
		Name:    filename,
		Parents: []string{parentID},
	}
	if strings.TrimSpace(mimeType) != "" {
		gf.MimeType = mimeType
	}

	created, err := d.svc.Files.Create(gf).Media(bytes.NewReader(data)).Fields("id").Do()
	if err != nil {
		return "", "", fmt.Errorf("upload: %w", err)
	}
	id := created.Id

	if err := d.makeFilePublic(id); err != nil {
		return "", "", err
	}

	return id, "https://drive.google.com/uc?id=" + id, nil
}

func (d *DriveService) makeFilePublic(fileID string) error {
	perm := &drive.Permission{
		Type: "anyone",
		Role: "reader",
	}
	if _, err := d.svc.Permissions.Create(fileID, perm).Do(); err != nil {
		return fmt.Errorf("set permission: %w", err)
	}
	return nil
}
