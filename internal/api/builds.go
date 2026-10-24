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

// preload добавляет проект и упорядоченные шаги к запросу сборок.
func preload(db *gorm.DB) *gorm.DB {
	return db.Preload("Project").Preload("Steps", func(transaction *gorm.DB) *gorm.DB { return transaction.Order("position") })
}

// builds возвращает доступные сборки с фильтрами и курсорной пагинацией.
func (serverAPI *API) builds(requestContext *gin.Context) {
	query := preload(serverAPI.visibleBuilds(currentUser(requestContext)))
	for parameter, column := range map[string]string{"project_id": "project_id", "status": "status", "branch": "ref", "environment": "environment"} {
		if filterValue := requestContext.Query(parameter); filterValue != "" {
			query = query.Where(column+" = ?", filterValue)
		}
	}
	for parameter, operator := range map[string]string{"from": ">=", "to": "<="} {
		if filterValue := requestContext.Query(parameter); filterValue != "" {
			timestamp, err := time.Parse(time.RFC3339, filterValue)
			if err != nil {
				fail(requestContext, 400, "dates must use RFC3339")
				return
			}
			query = query.Where("queued_at "+operator+" ?", timestamp)
		}
	}
	if filterValue := requestContext.Query("cursor"); filterValue != "" {
		cursorID, err := strconv.ParseUint(filterValue, 10, 64)
		if err != nil {
			fail(requestContext, 400, "invalid cursor")
			return
		}
		query = query.Where("id < ?", cursorID)
	}
	limit := parseLimit(requestContext, 20, 100)
	var builds []storage.Build
	if err := query.Order("id DESC").Limit(limit + 1).Find(&builds).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	next := ""
	if len(builds) > limit {
		builds = builds[:limit]
		next = strconv.Itoa(int(builds[len(builds)-1].ID))
	}
	requestContext.JSON(200, gin.H{"items": builds, "next_cursor": next})
}

// build возвращает сборку после проверки доступа к проекту.
func (serverAPI *API) build(requestContext *gin.Context) {
	buildID, ok := id(requestContext, "id")
	if !ok {
		return
	}
	build, ok := serverAPI.accessibleBuild(requestContext, buildID)
	if !ok {
		return
	}
	requestContext.JSON(200, build)
}

// cancel запрашивает отмену сборки с учётом прав на её текущее состояние.
func (serverAPI *API) cancel(requestContext *gin.Context) {
	buildID, ok := id(requestContext, "id")
	if !ok {
		return
	}
	build, ok := serverAPI.accessibleBuild(requestContext, buildID)
	if !ok {
		return
	}
	requestContext.Set("audit_project_id", build.ProjectID)
	requestContext.Set("audit_environment", build.Environment)
	pending, running := buildCancellationRights(currentUser(requestContext), build)
	if err := serverAPI.Queue.CancelWithPolicy(buildID, "user request", pending, running); err != nil {
		if errors.Is(err, queue.ErrCancelDenied) {
			fail(requestContext, 403, err.Error())
			return
		}
		fail(requestContext, 409, err.Error())
		return
	}
	requestContext.Status(202)
}

// retry повторно ставит завершённое задание в очередь с проверкой прав его окружения.
func (serverAPI *API) retry(requestContext *gin.Context) {
	buildID, ok := id(requestContext, "id")
	if !ok {
		return
	}
	build, ok := serverAPI.accessibleBuild(requestContext, buildID)
	if !ok {
		return
	}
	requestContext.Set("audit_project_id", build.ProjectID)
	requestContext.Set("audit_environment", build.Environment)
	if !canRun(currentUser(requestContext), build.Project) {
		fail(requestContext, 403, "build launch not permitted")
		return
	}
	if !storage.Terminal(build.Status) {
		fail(requestContext, 409, "build is not finished")
		return
	}
	if build.Environment == "production" && !manages(currentUser(requestContext), build.Project) {
		fail(requestContext, 403, "production deployment requires project management permission")
		return
	}
	build.TriggeredBy = "manual"
	build, duplicate, err := serverAPI.Queue.Enqueue(build, true)
	if err != nil {
		dbError(requestContext, err)
		return
	}
	auditBuild(requestContext, build, duplicate)
	requestContext.JSON(202, gin.H{"build_id": build.ID, "duplicate": duplicate})
}

// trigger проверяет проект, ветку и окружение; production допускает только продвижение готового релиза.
func (serverAPI *API) trigger(requestContext *gin.Context) {
	var input struct {
		Environment string `json:"environment"`
		ProjectID   uint   `json:"project_id"`
		Project     string `json:"project"`
		Ref         string `json:"ref"`
		CommitSHA   string `json:"commit_sha"`
		Priority    string `json:"priority"`
	}
	if requestContext.ShouldBindJSON(&input) != nil {
		fail(requestContext, 400, "invalid request")
		return
	}
	var project storage.Project
	query := serverAPI.DB
	if input.ProjectID > 0 {
		query = query.Where("id = ?", input.ProjectID)
	} else {
		query = query.Where("name = ?", input.Project)
	}
	if err := query.First(&project).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	requestContext.Set("audit_project_id", project.ID)
	if input.Environment == "staging" || input.Environment == "production" {
		requestContext.Set("audit_environment", input.Environment)
	} else if input.Environment == "" && project.Environments != nil {
		requestContext.Set("audit_environment", "staging")
	}
	if !canRun(currentUser(requestContext), project) {
		fail(requestContext, 403, "build launch not permitted")
		return
	}
	if input.Environment == "production" {
		fail(requestContext, 400, "production requires release promotion")
		return
	}
	if input.Environment != "" {
		if _, err := storage.ProjectForEnvironment(project, input.Environment); err != nil {
			fail(requestContext, 400, err.Error())
			return
		}
	}
	if input.Ref == "" {
		input.Ref = project.TargetBranch
	}
	if input.Ref != project.TargetBranch {
		fail(requestContext, 400, "only the configured target branch may be deployed")
		return
	}
	if input.CommitSHA != "" && !shaPattern.MatchString(input.CommitSHA) {
		fail(requestContext, 400, "invalid SHA")
		return
	}
	build, duplicate, err := serverAPI.Queue.Enqueue(storage.Build{Environment: input.Environment, ProjectID: project.ID, Ref: input.Ref, CommitSHA: input.CommitSHA, Priority: input.Priority, TriggeredBy: "manual"}, true)
	if err != nil {
		fail(requestContext, 400, err.Error())
		return
	}
	auditBuild(requestContext, build, duplicate)
	requestContext.JSON(202, gin.H{"build_id": build.ID, "duplicate": duplicate})
}

// queueList возвращает доступные ожидающие и выполняющиеся сборки.
func (serverAPI *API) queueList(requestContext *gin.Context) {
	var builds []storage.Build
	if err := preload(serverAPI.visibleBuilds(currentUser(requestContext))).Where("status IN ?", []string{"pending", "running", "cancel_requested"}).Order("id").Find(&builds).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	requestContext.JSON(200, gin.H{"items": builds})
}

// queueClear отменяет доступные ожидающие задачи, на отмену которых есть права.
func (serverAPI *API) queueClear(requestContext *gin.Context) {
	var builds []storage.Build
	if err := serverAPI.visibleBuilds(currentUser(requestContext)).Preload("Project").Where("status = ?", "pending").Find(&builds).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	cancelledCount := 0
	for _, build := range builds {
		pending, _ := buildCancellationRights(currentUser(requestContext), build)
		if pending && serverAPI.Queue.CancelWithPolicy(build.ID, "queue cleared", true, false) == nil {
			cancelledCount++
		}
	}
	requestContext.Set("audit_count", cancelledCount)
	requestContext.JSON(200, gin.H{"cancelled": cancelledCount})
}
