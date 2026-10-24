package retention

import (
	"fmt"
	"strconv"
	"time"

	"gitea-builder/internal/deployer"
	"gitea-builder/internal/storage"
)

// targetIdentity связывает историю с физическим назначением независимо от проекта и записи каталога.
func targetIdentity(target storage.ReleaseTarget) string {
	return deployer.SSHScope(storage.Project{DeployHost: target.Host, DeployPort: target.Port}) + ":" + strconv.Quote(target.DeployPath)
}

// protectedArtifacts сохраняет закреплённые, используемые и потенциально установленные версии всех проектов.
// После частичной ошибки защищаются новая и последняя подтверждённая версии соответствующей цели.
func protectedArtifacts(builds []storage.Build, releases []storage.Release) map[uint]bool {
	protected := make(map[uint]bool)
	byRelease := make(map[uint]storage.Release, len(releases))
	for _, release := range releases {
		byRelease[release.ID] = release
		if release.Pinned || release.Status == "deploying" {
			protected[release.ArtifactBuildID] = true
		}
	}
	// История старых SSH-сборок и S3 не содержит целей releases: сохраняем последнюю успешную попытку каждого окружения проекта.
	latestSuccess := make(map[string]storage.Build)
	releaseByBuild := make(map[uint]storage.Release, len(releases))
	for _, release := range releases {
		releaseByBuild[release.BuildID] = release
	}
	for _, build := range builds {
		if build.Status != "success" {
			continue
		}
		key := fmt.Sprintf("%d:%s", build.ProjectID, build.Environment)
		previous, exists := latestSuccess[key]
		if !exists || finishedAt(build).After(finishedAt(previous)) {
			latestSuccess[key] = build
		}
	}
	for _, build := range latestSuccess {
		identifier := build.ID
		if release, exists := releaseByBuild[build.ID]; exists {
			identifier = release.ArtifactBuildID
		}
		protected[identifier] = true
	}
	for _, build := range builds {
		if !storage.Terminal(build.Status) {
			protected[build.ID] = true
			if build.SourceReleaseID != nil {
				if source, ok := byRelease[*build.SourceReleaseID]; ok {
					protected[source.ArtifactBuildID] = true
				}
			}
		}
	}
	// releases поступают от БД в порядке убывания ID: первая подтверждённая запись является текущей.
	seen := make(map[string]bool)
	anchorStarted := make(map[string]time.Time)
	ambiguous := make(map[string]bool)
	for _, release := range releases {
		for _, target := range release.Targets {
			key := targetIdentity(target)
			if seen[key] {
				// Старая история могла быть записана до общих блокировок: перекрывающиеся окна не определяют установленную версию.
				if target.Status != "pending" && (release.FinishedAt == nil || anchorStarted[key].IsZero() || release.FinishedAt.After(anchorStarted[key])) {
					ambiguous[key] = true
				}
				if ambiguous[key] {
					protected[release.ArtifactBuildID] = true
				}
				continue
			}
			switch target.Status {
			case "success":
				protected[release.ArtifactBuildID] = true
				seen[key] = true
				anchorStarted[key] = release.CreatedAt
			case "failed", "rollback_failed", "interrupted", "deploying":
				protected[release.ArtifactBuildID] = true
			case "rolled_back", "pending": // Прежняя версия ищется в более ранней подтверждённой записи.
			default:
				protected[release.ArtifactBuildID] = true
			}
		}
	}
	return protected
}

// protectLatest сохраняет минимальное число последних существующих комплектов каждого проекта.
func protectLatest(assets []asset, builds []storage.Build, keep int, protected map[uint]bool) {
	existing := map[uint]bool{}
	for _, entry := range assets {
		if entry.kind == "artifacts" {
			existing[entry.buildID] = true
		}
	}
	counts := map[uint]int{}
	for _, build := range builds {
		if !existing[build.ID] || build.ArtifactsExpiredAt != nil || !storage.Terminal(build.Status) {
			continue
		}
		if counts[build.ProjectID] < keep {
			protected[build.ID] = true
			counts[build.ProjectID]++
		}
	}
}

// assetKey формирует ключ только для отчётов и сортировки без раскрытия путей хранения.
func assetKey(entry asset) string { return fmt.Sprintf("%s:%d", entry.kind, entry.buildID) }
