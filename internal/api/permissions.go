package api

import (
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gitea-builder/internal/storage"
)

func currentUser(c *gin.Context) storage.User { return c.MustGet("user").(storage.User) }
func visibleProjects(db *gorm.DB, u storage.User) *gorm.DB {
	if u.Role == "admin" {
		return db
	}
	return db.Where("owner_id IS NULL OR owner_id = ?", u.ID)
}

func (a *API) visibleBuilds(u storage.User) *gorm.DB {
	if u.Role == "admin" {
		return a.DB
	}
	return a.DB.Where("project_id IN (?)", visibleProjects(a.DB.Model(&storage.Project{}), u).Select("id"))
}

func owns(u storage.User, p storage.Project) bool    { return p.OwnerID != nil && *p.OwnerID == u.ID }
func manages(u storage.User, p storage.Project) bool { return u.Role == "admin" || owns(u, p) }
func canRun(u storage.User, p storage.Project) bool {
	return manages(u, p) || (p.OwnerID == nil && u.Role == "operator")
}

func cancellationRights(u storage.User, p storage.Project) (bool, bool) {
	if manages(u, p) {
		return true, true
	}
	if p.OwnerID != nil {
		return false, false
	}
	return u.CanCancelSharedTasks || u.Role == "operator", u.CanStopSharedBuilds || u.Role == "operator"
}

func (a *API) accessibleBuild(c *gin.Context, bid uint) (storage.Build, bool) {
	var b storage.Build
	if err := preload(a.visibleBuilds(currentUser(c))).First(&b, bid).Error; err != nil {
		dbError(c, err)
		return b, false
	}
	return b, true
}
