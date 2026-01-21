package services

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func resolveUploadsDir() string {
	dir := strings.TrimSpace(os.Getenv("UPLOADS_DIR"))
	if dir == "" {
		return "uploads"
	}
	return dir
}

func SaveBase64Image(b64 string, subdir string) (string, error) {
	data, contentType, err := decodeBase64Image(b64)
	if err != nil {
		return "", err
	}

	return savePrimaryImage(b64, data, contentType, subdir)
}

func SaveBase64ImageWithDrive(b64 string, subdir string) (string, string, string, error) {
	data, contentType, err := decodeBase64Image(b64)
	if err != nil {
		return "", "", "", err
	}

	primaryURL, err := savePrimaryImage(b64, data, contentType, subdir)
	if err != nil {
		return "", "", "", err
	}

	if !driveConfigOK() {
		return primaryURL, "", "", nil
	}

	driveSvc, err := getDriveService()
	if err != nil {
		log.Printf("drive init failed: %v", err)
		return primaryURL, "", "", nil
	}

	folderID, _, err := driveSvc.EnsureFolder(subdir, driveSvc.RootFolderID())
	if err != nil {
		log.Printf("drive ensure folder failed: %v", err)
		return primaryURL, "", "", nil
	}

	driveData := data
	driveContentType := contentType
	if strings.HasPrefix(primaryURL, "http://") || strings.HasPrefix(primaryURL, "https://") {
		downloaded, ct, err := downloadImage(primaryURL)
		if err != nil {
			log.Printf("drive download failed: %v", err)
		} else {
			driveData = downloaded
			if ct != "" {
				driveContentType = ct
			}
		}
	}

	ext := extensionForContentType(driveContentType)
	filename := fmt.Sprintf("%s_%d%s", sanitizeName(subdir), time.Now().UnixNano(), ext)
	fileID, viewURL, err := driveSvc.UploadBytes(folderID, filename, driveContentType, driveData)
	if err != nil {
		log.Printf("drive upload failed: %v", err)
		return primaryURL, "", "", nil
	}

	return primaryURL, fileID, viewURL, nil
}

func savePrimaryImage(b64 string, data []byte, contentType, subdir string) (string, error) {
	if cloudName, apiKey, apiSecret, ok := cloudinaryConfig(); ok {
		payload := normalizeBase64DataURI(b64, contentType)
		return uploadToCloudinary(cloudName, apiKey, apiSecret, payload, subdir)
	}

	baseDir := resolveUploadsDir()
	dir := filepath.Join(baseDir, subdir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("mkdir uploads dir: %w", err)
	}

	ext := extensionForContentType(contentType)
	filename := fmt.Sprintf("%d%s", time.Now().UnixNano(), ext)
	fullpath := filepath.Join(dir, filename)

	if err := os.WriteFile(fullpath, data, 0644); err != nil {
		return "", fmt.Errorf("write file: %w", err)
	}

	// เก็บลง DB เป็น "faces/xxx.jpg"
	return filepath.ToSlash(filepath.Join(subdir, filename)), nil
}

func decodeBase64Image(b64 string) ([]byte, string, error) {
	payload := strings.TrimSpace(b64)
	if payload == "" {
		return nil, "", fmt.Errorf("empty base64 image")
	}

	contentType := "image/jpeg"
	if idx := strings.Index(payload, "base64,"); idx >= 0 {
		meta := payload[:idx]
		payload = payload[idx+7:]
		if strings.HasPrefix(meta, "data:") {
			if semi := strings.Index(meta, ";"); semi > 5 {
				ct := strings.TrimSpace(strings.TrimPrefix(meta[:semi], "data:"))
				if ct != "" {
					contentType = ct
				}
			}
		}
	}

	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, "", fmt.Errorf("decode base64: %w", err)
	}

	return data, contentType, nil
}

func normalizeBase64DataURI(b64 string, contentType string) string {
	payload := strings.TrimSpace(b64)
	if payload == "" {
		return payload
	}
	if strings.Contains(payload, "base64,") {
		return payload
	}
	if strings.TrimSpace(contentType) == "" {
		contentType = "image/jpeg"
	}
	return fmt.Sprintf("data:%s;base64,%s", contentType, payload)
}

func extensionForContentType(contentType string) string {
	switch strings.ToLower(strings.TrimSpace(contentType)) {
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/jpg", "image/jpeg":
		return ".jpg"
	default:
		return ".jpg"
	}
}

func downloadImage(rawURL string) ([]byte, string, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("download build request: %w", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("download request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("download status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("download read: %w", err)
	}

	return body, strings.TrimSpace(resp.Header.Get("Content-Type")), nil
}

type cloudinaryUploadResponse struct {
	SecureURL string `json:"secure_url"`
	URL       string `json:"url"`
	Error     struct {
		Message string `json:"message"`
	} `json:"error"`
}

func cloudinaryConfig() (string, string, string, bool) {
	cloudName := strings.TrimSpace(os.Getenv("CLOUDINARY_CLOUD_NAME"))
	apiKey := strings.TrimSpace(os.Getenv("CLOUDINARY_API_KEY"))
	apiSecret := strings.TrimSpace(os.Getenv("CLOUDINARY_API_SECRET"))
	if cloudName == "" || apiKey == "" || apiSecret == "" {
		return "", "", "", false
	}
	return cloudName, apiKey, apiSecret, true
}

func uploadToCloudinary(cloudName, apiKey, apiSecret, b64, folder string) (string, error) {
	payload := strings.TrimSpace(b64)
	if payload == "" {
		return "", fmt.Errorf("empty base64 image")
	}
	if !strings.Contains(payload, "base64,") {
		return "", fmt.Errorf("cloudinary upload expects base64 data URI")
	}

	timestamp := time.Now().Unix()
	paramsToSign := map[string]string{
		"timestamp": fmt.Sprintf("%d", timestamp),
	}
	if strings.TrimSpace(folder) != "" {
		paramsToSign["folder"] = strings.TrimSpace(folder)
	}
	signature := cloudinarySignature(paramsToSign, apiSecret)

	form := url.Values{}
	form.Set("file", payload)
	form.Set("api_key", apiKey)
	form.Set("timestamp", paramsToSign["timestamp"])
	form.Set("signature", signature)
	if v, ok := paramsToSign["folder"]; ok {
		form.Set("folder", v)
	}

	uploadURL := fmt.Sprintf("https://api.cloudinary.com/v1_1/%s/image/upload", cloudName)
	resp, err := http.PostForm(uploadURL, form)
	if err != nil {
		return "", fmt.Errorf("cloudinary upload failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("cloudinary read response: %w", err)
	}

	var parsed cloudinaryUploadResponse
	_ = json.Unmarshal(body, &parsed)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if parsed.Error.Message != "" {
			return "", fmt.Errorf("cloudinary upload error: %s", parsed.Error.Message)
		}
		return "", fmt.Errorf("cloudinary upload status %d", resp.StatusCode)
	}

	if parsed.SecureURL != "" {
		return parsed.SecureURL, nil
	}
	if parsed.URL != "" {
		return parsed.URL, nil
	}
	return "", fmt.Errorf("cloudinary upload: missing url in response")
}

func cloudinarySignature(params map[string]string, secret string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var sb strings.Builder
	for i, k := range keys {
		if i > 0 {
			sb.WriteString("&")
		}
		sb.WriteString(k)
		sb.WriteString("=")
		sb.WriteString(params[k])
	}
	sb.WriteString(secret)

	sum := sha1.Sum([]byte(sb.String()))
	return hex.EncodeToString(sum[:])
}
