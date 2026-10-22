package api

import (
	"errors"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gitea-builder/internal/queue"
	"gitea-builder/internal/storage"
)

func preload(db *gorm.DB) *gorm.DB {
	return db.Preload("Project").Preload("Steps", func(tx *gorm.DB) *gorm.DB { return tx.Order("position") })
}

func (a *API) builds(c *gin.Context) {
	q := preload(a.visibleBuilds(currentUser(c)))
	for param, col := range map[string]string{"project_id": "project_id", "status": "status", "branch": "ref"} {
		if v := c.Query(param); v != "" {
			q = q.Where(col+" = ?", v)
		}
	}
	for param, op := range map[string]string{"from": ">=", "to": "<="} {
		if v := c.Query(param); v != "" {
			t, e := time.Parse(time.RFC3339, v)
			if e != nil {
				fail(c, 400, "dates must use RFC3339")
				return
			}
			q = q.Where("queued_at "+op+" ?", t)
		}
	}
	if v := c.Query("cursor"); v != "" {
		n, e := strconv.ParseUint(v, 10, 64)
		if e != nil {
			fail(c, 400, "invalid cursor")
			return
		}
		q = q.Where("id < ?", n)
	}
	limit := parseLimit(c, 20, 100)
	var bs []storage.Build
	if e := q.Order("id DESC").Limit(limit + 1).Find(&bs).Error; e != nil {
		dbError(c, e)
		return
	}
	next := ""
	if len(bs) > limit {
		bs = bs[:limit]
		next = strconv.Itoa(int(bs[len(bs)-1].ID))
	}
	c.JSON(200, gin.H{"items": bs, "next_cursor": next})
}

func (a *API) build(c *gin.Context) {
	bid, ok := id(c, "id")
	if !ok {
		return
	}
	b, ok := a.accessibleBuild(c, bid)
	if !ok {
		return
	}
	c.JSON(200, b)
}

func (a *API) cancel(c *gin.Context) {
	bid, ok := id(c, "id")
	if !ok {
		return
	}
	b, ok := a.accessibleBuild(c, bid)
	if !ok {
		return
	}
	pending, running := cancellationRights(currentUser(c), b.Project)
	if e := a.Queue.CancelWithPolicy(bid, "user request", pending, running); e != nil {
		if errors.Is(e, queue.ErrCancelDenied) {
			fail(c, 403, e.Error())
			return
		}
		fail(c, 409, e.Error())
		return
	}
	c.Status(202)
}

func (a *API) retry(c *gin.Context) {
	bid, ok := id(c, "id")
	if !ok {
		return
	}
	b, ok := a.accessibleBuild(c, bid)
	if !ok {
		return
	}
	if !canRun(currentUser(c), b.Project) {
		fail(c, 403, "build launch not permitted")
		return
	}
	if !storage.Terminal(b.Status) {
		fail(c, 409, "build is not finished")
		return
	}
	b.TriggeredBy = "manual"
	b, duplicate, e := a.Queue.Enqueue(b, true)
	if e != nil {
		dbError(c, e)
		return
	}
	c.JSON(202, gin.H{"build_id": b.ID, "duplicate": duplicate})
}

func (a *API) trigger(c *gin.Context) {
	var in struct {
		ProjectID uint   `json:"project_id"`
		Project   string `json:"project"`
		Ref       string `json:"ref"`
		CommitSHA string `json:"commit_sha"`
		Priority  string `json:"priority"`
	}
	if c.ShouldBindJSON(&in) != nil {
		fail(c, 400, "invalid request")
		return
	}
	var p storage.Project
	q := a.DB
	if in.ProjectID > 0 {
		q = q.Where("id = ?", in.ProjectID)
	} else {
		q = q.Where("name = ?", in.Project)
	}
	if e := q.First(&p).Error; e != nil {
		dbError(c, e)
		return
	}
	if !canRun(currentUser(c), p) {
		fail(c, 403, "build launch not permitted")
		return
	}
	if in.Ref == "" {
		in.Ref = p.TargetBranch
	}
	if in.Ref != p.TargetBranch {
		fail(c, 400, "only the configured target branch may be deployed")
		return
	}
	if in.CommitSHA != "" && !shaPattern.MatchString(in.CommitSHA) {
		fail(c, 400, "invalid SHA")
		return
	}
	b, dup, e := a.Queue.Enqueue(storage.Build{ProjectID: p.ID, Ref: in.Ref, CommitSHA: in.CommitSHA, Priority: in.Priority, TriggeredBy: "manual"}, true)
	if e != nil {
		fail(c, 400, e.Error())
		return
	}
	c.JSON(202, gin.H{"build_id": b.ID, "duplicate": dup})
}

func (a *API) queueList(c *gin.Context) {
	var bs []storage.Build
	if e := preload(a.visibleBuilds(currentUser(c))).Where("status IN ?", []string{"pending", "running", "cancel_requested"}).Order("id").Find(&bs).Error; e != nil {
		dbError(c, e)
		return
	}
	c.JSON(200, gin.H{"items": bs})
}

func (a *API) queueClear(c *gin.Context) {
	var bs []storage.Build
	if e := a.visibleBuilds(currentUser(c)).Preload("Project").Where("status = ?", "pending").Find(&bs).Error; e != nil {
		dbError(c, e)
		return
	}
	n := 0
	for _, b := range bs {
		pending, _ := cancellationRights(currentUser(c), b.Project)
		if pending && a.Queue.CancelWithPolicy(b.ID, "queue cleared", true, false) == nil {
			n++
		}
	}
	c.JSON(200, gin.H{"cancelled": n})
}
