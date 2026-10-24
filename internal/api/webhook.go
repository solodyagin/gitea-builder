package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"

	"gitea-builder/internal/storage"
)

var shaPattern = regexp.MustCompile(`^[0-9a-fA-F]{40}([0-9a-fA-F]{24})?$`)

// webhook проверяет HMAC push-события и ставит сборку целевой ветки в очередь.
func (serverAPI *API) webhook(requestContext *gin.Context) {
	result := "rejected"
	defer func() {
		if serverAPI.metrics != nil {
			serverAPI.metrics.WithLabelValues(result).Inc()
		}
	}()
	projectID, ok := id(requestContext, "project_id")
	if !ok {
		return
	}
	var project storage.Project
	if err := serverAPI.DB.First(&project, projectID).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	body, err := io.ReadAll(requestContext.Request.Body)
	if err != nil {
		fail(requestContext, 413, "payload too large")
		return
	}
	secret, err := storage.Decrypt(serverAPI.Config.SecretKey, project.WebhookSecret)
	if err != nil {
		fail(requestContext, 500, "secret unavailable")
		return
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	signature, err := hex.DecodeString(requestContext.GetHeader("X-Gitea-Signature"))
	if err != nil || !hmac.Equal(signature, mac.Sum(nil)) {
		fail(requestContext, 401, "invalid signature")
		return
	}
	if requestContext.GetHeader("X-Gitea-Event") != "push" {
		result = "ignored"
		requestContext.Status(204)
		return
	}
	var input struct {
		Ref, After string
		Deleted    bool
		HeadCommit struct {
			Message string
			Author  struct{ Name string }
		} `json:"head_commit"`
	}
	if json.Unmarshal(body, &input) != nil {
		fail(requestContext, 400, "invalid JSON")
		return
	}
	if input.Deleted || strings.Trim(input.After, "0") == "" || input.Ref != "refs/heads/"+project.TargetBranch {
		result = "ignored"
		requestContext.Status(204)
		return
	}
	if !shaPattern.MatchString(input.After) {
		fail(requestContext, 400, "invalid commit SHA")
		return
	}
	build, duplicate, err := serverAPI.Queue.Enqueue(storage.Build{ProjectID: project.ID, CommitSHA: strings.ToLower(input.After), Ref: project.TargetBranch, CommitMessage: input.HeadCommit.Message, CommitAuthor: input.HeadCommit.Author.Name, TriggeredBy: "webhook", Priority: "normal"}, false)
	if err != nil {
		dbError(requestContext, err)
		return
	}
	result = "accepted"
	if duplicate {
		result = "duplicate"
	}
	auditBuild(requestContext, build, duplicate)
	serverAPI.recordAuditEvent(requestContext, storage.AuditEvent{ActorType: "webhook", Action: "build.webhook", ResourceType: "build"}, 202)
	requestContext.JSON(202, gin.H{"build_id": build.ID, "duplicate": duplicate})
}
