package deployer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"os"
	"path"
	"path/filepath"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"gitea-builder/internal/storage"
)

// UploadS3 overwrites matching keys, preserving other objects in the bucket.
// Static credentials are explicit: never inherit the builder host's AWS identity.
func (c *Client) UploadS3(ctx context.Context, p storage.Project, dir string, out io.Writer) error {
	if p.S3Target == nil {
		return errors.New("S3 destination required")
	}
	if err := storage.ValidateS3Prefix(p.DeployPath); err != nil {
		return err
	}
	target := p.S3Target
	values := make([]string, 3)
	for i, ciphertext := range []string{target.S3AccessKey, target.S3SecretKey, target.S3SessionToken} {
		if ciphertext == "" {
			continue
		}
		value, err := storage.Decrypt(c.Config.SecretKey, ciphertext)
		if err != nil {
			return errors.New("cannot decrypt S3 credentials")
		}
		values[i] = value
	}
	if values[0] == "" || values[1] == "" {
		return errors.New("S3 credentials required")
	}
	cfg := aws.Config{Region: target.S3Region, Credentials: credentials.NewStaticCredentialsProvider(values[0], values[1], values[2]), RetryMaxAttempts: 3}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.UsePathStyle = target.S3PathStyle
		if target.S3Endpoint != "" {
			o.BaseEndpoint = aws.String(target.S3Endpoint)
		}
	})
	count := 0
	err := filepath.WalkDir(dir, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return errors.New("S3 artifacts must be regular files")
		}
		relative, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		objectKey := path.Join(p.DeployPath, filepath.ToSlash(relative))
		if len(objectKey) > 1024 {
			return errors.New("S3 object key exceeds 1024 bytes")
		}
		file, err := os.Open(name)
		if err != nil {
			return err
		}
		defer file.Close()
		contentType := mime.TypeByExtension(filepath.Ext(name))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		_, err = client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(target.S3Bucket), Key: aws.String(objectKey), Body: file, ContentType: aws.String(contentType)})
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Service error bodies can echo credentials; do not forward them to build logs.
			return errors.New("S3 upload failed; check destination, credentials and PutObject permission")
		}
		count++
		_, err = fmt.Fprintf(out, "Uploaded %s\n", objectKey)
		return err
	})
	if err != nil {
		return err
	}
	if count == 0 {
		return errors.New("no S3 artifacts to upload")
	}
	return nil
}
