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

func (a *API) webhook(c *gin.Context) {
	result := "rejected"
	defer func() {
		if a.metrics != nil {
			a.metrics.WithLabelValues(result).Inc()
		}
	}()
	pid, ok := id(c, "project_id")
	if !ok {
		return
	}
	var p storage.Project
	if e := a.DB.First(&p, pid).Error; e != nil {
		dbError(c, e)
		return
	}
	body, e := io.ReadAll(c.Request.Body)
	if e != nil {
		fail(c, 413, "payload too large")
		return
	}
	secret, e := storage.Decrypt(a.Config.SecretKey, p.WebhookSecret)
	if e != nil {
		fail(c, 500, "secret unavailable")
		return
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	sig, e := hex.DecodeString(c.GetHeader("X-Gitea-Signature"))
	if e != nil || !hmac.Equal(sig, mac.Sum(nil)) {
		fail(c, 401, "invalid signature")
		return
	}
	if c.GetHeader("X-Gitea-Event") != "push" {
		result = "ignored"
		c.Status(204)
		return
	}
	var in struct {
		Ref, After string
		Deleted    bool
		HeadCommit struct {
			Message string
			Author  struct{ Name string }
		} `json:"head_commit"`
	}
	if json.Unmarshal(body, &in) != nil {
		fail(c, 400, "invalid JSON")
		return
	}
	if in.Deleted || strings.Trim(in.After, "0") == "" || in.Ref != "refs/heads/"+p.TargetBranch {
		result = "ignored"
		c.Status(204)
		return
	}
	if !shaPattern.MatchString(in.After) {
		fail(c, 400, "invalid commit SHA")
		return
	}
	b, duplicate, e := a.Queue.Enqueue(storage.Build{ProjectID: p.ID, CommitSHA: strings.ToLower(in.After), Ref: p.TargetBranch, CommitMessage: in.HeadCommit.Message, CommitAuthor: in.HeadCommit.Author.Name, TriggeredBy: "webhook", Priority: "normal"}, false)
	if e != nil {
		dbError(c, e)
		return
	}
	result = "accepted"
	if duplicate {
		result = "duplicate"
	}
	c.JSON(202, gin.H{"build_id": b.ID, "duplicate": duplicate})
}
