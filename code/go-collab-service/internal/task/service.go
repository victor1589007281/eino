package task

import (
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/openclaw-collab/go-collab-service/internal/common"
	"github.com/openclaw-collab/go-collab-service/internal/feishu"
	"gorm.io/gorm"
)

var validTransitions = map[string][]string{
	"created":     {"assigned"},
	"assigned":    {"in_progress", "paused"},
	"in_progress": {"blocked", "review", "error", "paused", "completed"},
	"blocked":     {"in_progress", "paused", "error"},
	"review":      {"rejected", "completed"},
	"rejected":    {"in_progress"},
	"error":       {"in_progress", "paused"},
	"paused":      {"in_progress", "assigned"},
}

type Service struct {
	db        *gorm.DB
	feishuSvc *feishu.Service
}

func NewService(db *gorm.DB, feishuSvc *feishu.Service) *Service {
	return &Service{db: db, feishuSvc: feishuSvc}
}

func (s *Service) Create(t *common.Task) error {
	if t.ID == "" {
		t.ID = "T" + uuid.New().String()[:8]
	}
	if t.Status == "" {
		t.Status = "created"
	}
	if t.Topology == "" {
		t.Topology = "free"
	}

	// Build materialized path
	if t.ParentID != nil && *t.ParentID != "" {
		parent, err := s.Get(*t.ParentID)
		if err != nil {
			return fmt.Errorf("parent task not found: %s", *t.ParentID)
		}
		t.Path = parent.Path + "/" + t.ID
		t.Level = parent.Level + 1
	} else {
		t.Path = t.ID
		t.Level = 0
	}

	t.CreatedAt = time.Now()
	t.UpdatedAt = time.Now()
	return s.db.Create(t).Error
}

func (s *Service) Get(id string) (*common.Task, error) {
	var t common.Task
	if err := s.db.First(&t, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Service) UpdateStatus(id, newStatus string, fields map[string]interface{}) error {
	t, err := s.Get(id)
	if err != nil {
		return fmt.Errorf("task not found: %s", id)
	}

	if !isValidTransition(t.Status, newStatus) {
		return fmt.Errorf("invalid transition: %s -> %s", t.Status, newStatus)
	}

	// DAG dependency check
	if newStatus == "in_progress" && len(t.DependsOn) > 0 {
		for _, depID := range t.DependsOn {
			dep, err := s.Get(depID)
			if err != nil {
				return fmt.Errorf("dependency not found: %s", depID)
			}
			if dep.Status != "completed" {
				return fmt.Errorf("dependency %s not completed (status: %s)", depID, dep.Status)
			}
		}
	}

	updates := map[string]interface{}{
		"status":     newStatus,
		"updated_at": time.Now(),
	}
	for k, v := range fields {
		updates[k] = v
	}
	if newStatus == "completed" {
		now := time.Now()
		updates["completed_at"] = &now
	}

	if err := s.db.Model(&common.Task{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		return err
	}

	// Record activity
	s.addActivity(id, "status_change", t.Assignee, fmt.Sprintf("%s -> %s", t.Status, newStatus))

	// Status propagation
	s.propagateStatus(t, newStatus)

	return nil
}

func (s *Service) Update(id string, fields map[string]interface{}) error {
	fields["updated_at"] = time.Now()
	return s.db.Model(&common.Task{}).Where("id = ?", id).Updates(fields).Error
}

func (s *Service) Query(params TaskQueryParams) ([]common.Task, error) {
	var tasks []common.Task
	q := s.db.Model(&common.Task{})

	if params.ProjectID != "" {
		q = q.Where("project_id = ?", params.ProjectID)
	}
	if params.Assignee != "" {
		q = q.Where("assignee = ?", params.Assignee)
	}
	if params.Status != "" {
		q = q.Where("status = ?", params.Status)
	}
	if params.ParentTaskID != "" {
		if params.IncludeSubtree {
			q = q.Where("path LIKE ?", "%"+params.ParentTaskID+"%")
		} else {
			q = q.Where("parent_id = ?", params.ParentTaskID)
		}
	}

	if err := q.Order("created_at ASC").Find(&tasks).Error; err != nil {
		return nil, err
	}
	return tasks, nil
}

func (s *Service) GetTree(id string) ([]common.Task, error) {
	var tasks []common.Task
	t, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if err := s.db.Where("path LIKE ?", t.Path+"%").Order("path ASC").Find(&tasks).Error; err != nil {
		return nil, err
	}
	return tasks, nil
}

func (s *Service) GetAncestors(id string) ([]common.Task, error) {
	t, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	var ancestors []common.Task
	current := t
	for current.ParentID != nil && *current.ParentID != "" {
		parent, err := s.Get(*current.ParentID)
		if err != nil {
			break
		}
		ancestors = append([]common.Task{*parent}, ancestors...)
		current = parent
	}
	return ancestors, nil
}

func (s *Service) GetStats(projectID string) common.TaskStats {
	var stats common.TaskStats
	q := s.db.Model(&common.Task{})
	if projectID != "" {
		q = q.Where("project_id = ?", projectID)
	}
	q.Count(&stats.Total)
	s.db.Model(&common.Task{}).Where("project_id = ? AND status = ?", projectID, "in_progress").Count(&stats.InProgress)
	s.db.Model(&common.Task{}).Where("project_id = ? AND status = ?", projectID, "blocked").Count(&stats.Blocked)
	s.db.Model(&common.Task{}).Where("project_id = ? AND status = ?", projectID, "completed").Count(&stats.Completed)
	s.db.Model(&common.Task{}).Where("project_id = ? AND status = ?", projectID, "review").Count(&stats.Review)
	return stats
}

func (s *Service) AddActivity(taskID, actType, actorID, content string) error {
	return s.addActivity(taskID, actType, actorID, content)
}

func (s *Service) GetActivities(taskID string) ([]common.TaskActivity, error) {
	var activities []common.TaskActivity
	if err := s.db.Where("task_id = ?", taskID).Order("created_at DESC").Limit(50).Find(&activities).Error; err != nil {
		return nil, err
	}
	return activities, nil
}

func (s *Service) FindStuckTasks(timeout time.Duration) ([]common.Task, error) {
	threshold := time.Now().Add(-timeout)
	var tasks []common.Task
	if err := s.db.Where("status = ? AND updated_at < ?", "in_progress", threshold).Find(&tasks).Error; err != nil {
		return nil, err
	}
	return tasks, nil
}

// --- Artifacts ---

func (s *Service) SaveArtifact(a *common.Artifact) error {
	if a.ID == "" {
		a.ID = "A" + uuid.New().String()[:8]
	}
	a.CreatedAt = time.Now()

	if err := s.db.Create(a).Error; err != nil {
		return err
	}

	// Link to task
	var t common.Task
	if err := s.db.First(&t, "id = ?", a.TaskID).Error; err == nil {
		artifacts := append(t.Artifacts, a.ID)
		s.db.Model(&t).Update("artifacts", artifacts)
	}
	return nil
}

func (s *Service) GetArtifacts(taskID string) ([]common.Artifact, error) {
	var artifacts []common.Artifact
	if err := s.db.Where("task_id = ?", taskID).Order("created_at DESC").Find(&artifacts).Error; err != nil {
		return nil, err
	}
	return artifacts, nil
}

// --- Internal ---

func (s *Service) addActivity(taskID, actType, actorID, content string) error {
	act := common.TaskActivity{
		ID:        uuid.New().String(),
		TaskID:    taskID,
		Type:      actType,
		ActorID:   actorID,
		Content:   content,
		CreatedAt: time.Now(),
	}
	return s.db.Create(&act).Error
}

func (s *Service) propagateStatus(t *common.Task, newStatus string) {
	switch newStatus {
	case "completed":
		s.checkSiblingsCompleted(t)
		s.notifyDependents(t.ID)
	case "paused":
		s.cascadePause(t.ID)
	}
}

func (s *Service) checkSiblingsCompleted(t *common.Task) {
	if t.ParentID == nil || *t.ParentID == "" {
		return
	}
	var count int64
	s.db.Model(&common.Task{}).Where("parent_id = ? AND status != ?", *t.ParentID, "completed").Count(&count)
	if count == 0 {
		_ = s.UpdateStatus(*t.ParentID, "review", nil)
	}
}

func (s *Service) notifyDependents(completedID string) {
	var dependents []common.Task
	s.db.Where("depends_on::text LIKE ?", "%"+completedID+"%").Find(&dependents)
	for _, dep := range dependents {
		allReady := true
		for _, reqID := range dep.DependsOn {
			req, err := s.Get(reqID)
			if err != nil || req.Status != "completed" {
				allReady = false
				break
			}
		}
		if allReady && dep.Status == "assigned" {
			s.addActivity(dep.ID, "dependencies_ready", "system",
				fmt.Sprintf("All dependencies completed, task can start"))
		}
	}
}

func (s *Service) cascadePause(parentID string) {
	var children []common.Task
	s.db.Where("parent_id = ? AND status IN ?", parentID, []string{"in_progress", "assigned"}).Find(&children)
	for _, child := range children {
		s.db.Model(&child).Updates(map[string]interface{}{
			"status":     "paused",
			"updated_at": time.Now(),
		})
		s.addActivity(child.ID, "status_change", "system", "Cascade paused from parent")
		s.cascadePause(child.ID)
	}
}

// --- Heartbeat & Progress ---

// TaskProgress 任务进度信息
type TaskProgress struct {
	TaskID           string    `json:"task_id"`
	Status           string    `json:"status"`
	Progress         float64   `json:"progress"`          // 0-100
	LastHeartbeatAt  time.Time `json:"last_heartbeat_at"`
	AgentID          string    `json:"agent_id"`
	Message          string    `json:"message"`
	SubtaskCount     int       `json:"subtask_count"`
	CompletedSubtasks int      `json:"completed_subtasks"`
}

// UpdateHeartbeat 更新任务心跳
func (s *Service) UpdateHeartbeat(taskID, agentID string, progress float64, status, message string, subtaskCount int) error {
	t, err := s.Get(taskID)
	if err != nil {
		return fmt.Errorf("task not found: %s", taskID)
	}

	// 验证 agent 是否有权限更新此任务
	if t.Assignee != "" && t.Assignee != agentID {
		return fmt.Errorf("agent %s is not assigned to task %s", agentID, taskID)
	}

	updates := map[string]interface{}{
		"updated_at": time.Now(),
	}

	// 更新进度
	if progress > 0 {
		updates["progress"] = progress
	}

	// 如果提供了状态，更新状态
	if status != "" && status != t.Status {
		if !isValidTransition(t.Status, status) {
			return fmt.Errorf("invalid status transition: %s -> %s", t.Status, status)
		}
		updates["status"] = status
	}

	// 更新任务元数据
	if err := s.db.Model(&common.Task{}).Where("id = ?", taskID).Updates(updates).Error; err != nil {
		return err
	}

	// 记录心跳活动
	heartbeatMsg := fmt.Sprintf("Heartbeat: progress=%.1f%%", progress)
	if message != "" {
		heartbeatMsg += ", " + message
	}
	s.addActivity(taskID, "heartbeat", agentID, heartbeatMsg)

	return nil
}

// GetProgress 获取任务进度
func (s *Service) GetProgress(taskID string) (*TaskProgress, error) {
	t, err := s.Get(taskID)
	if err != nil {
		return nil, err
	}

	// 计算子任务完成情况
	var completedSubtasks int
	var totalSubtasks int
	children, _ := s.GetTree(taskID)
	if len(children) > 1 {
		totalSubtasks = len(children) - 1 // 排除自己
		for _, child := range children {
			if child.ID != taskID && child.Status == "completed" {
				completedSubtasks++
			}
		}
	}

	// 计算进度百分比
	progress := 0.0
	if totalSubtasks > 0 {
		progress = float64(completedSubtasks) / float64(totalSubtasks) * 100
	} else if t.Status == "completed" {
		progress = 100
	} else if t.Status == "in_progress" {
		progress = 50 // 默认进行中为 50%
	}

	return &TaskProgress{
		TaskID:            t.ID,
		Status:            t.Status,
		Progress:          progress,
		LastHeartbeatAt:   t.UpdatedAt,
		AgentID:           t.Assignee,
		CompletedSubtasks: completedSubtasks,
		SubtaskCount:      totalSubtasks,
	}, nil
}

// FindStaleTasks 查找长时间未更新心跳的任务
func (s *Service) FindStaleTasks(timeout time.Duration) ([]common.Task, error) {
	threshold := time.Now().Add(-timeout)
	var tasks []common.Task
	if err := s.db.Where("status = ? AND updated_at < ?", "in_progress", threshold).Find(&tasks).Error; err != nil {
		return nil, err
	}
	return tasks, nil
}

// --- Assignment ACK & Notification ---

// SendAssignmentACK 发送任务分派 ACK 通知（飞书消息）
func (s *Service) SendAssignmentACK(taskID, assignee, title, channelID, projectID string) error {
	// 记录 ACK 活动
	s.addActivity(taskID, "agent_message", "system", fmt.Sprintf("Task assigned to %s", assignee))

	// 发送飞书消息通知
	if s.feishuSvc != nil && channelID != "" {
		content := fmt.Sprintf("📋 **新任务分派**\n\n"+
			"**任务**: %s\n"+
			"**ID**: %s\n"+
			"**执行者**: @%s\n"+
			"**项目**: %s\n\n"+
			"请确认收到任务，并开始执行。如有疑问请及时沟通。",
			title, taskID, assignee, projectID)

		err := s.feishuSvc.Send(feishu.SendRequest{
			AgentID:   assignee,
			ChannelID: channelID,
			Content:   content,
		})
		if err != nil {
			fmt.Printf("[ACK] Failed to send Feishu message: %v\n", err)
			// 记录失败但不中断流程
			s.addActivity(taskID, "tool_error", "system", fmt.Sprintf("Failed to send ACK notification: %v", err))
		} else {
			fmt.Printf("[ACK] Feishu notification sent to %s for task %s\n", assignee, taskID)
		}
	} else {
		fmt.Printf("[ACK] Task %s assigned to %s (no Feishu service or channel)\n", taskID, assignee)
	}

	return nil
}

// GetTasksByAssignee 获取指定 agent 的任务列表
func (s *Service) GetTasksByAssignee(agentID, status, projectID string) ([]common.Task, error) {
	var tasks []common.Task
	query := s.db.Where("assignee = ?", agentID)

	if status != "" {
		query = query.Where("status = ?", status)
	}
	if projectID != "" {
		query = query.Where("project_id = ?", projectID)
	}

	if err := query.Order("updated_at DESC").Find(&tasks).Error; err != nil {
		return nil, err
	}

	return tasks, nil
}

// GetProjectByID 根据 ID 查询项目
func (s *Service) GetProjectByID(projectID string) (common.Project, error) {
	var project common.Project
	err := s.db.First(&project, "id = ?", projectID).Error
	return project, err
}

// GetTasksForHeartbeat 获取需要进行心跳汇报的任务
// 对于 RD_MANAGER，按项目返回团队所有任务；对于其他 Agent，只返回自己的任务
func (s *Service) GetTasksForHeartbeat(agentID, projectID string) ([]common.Task, error) {
	var tasks []common.Task
	
	// RD_MANAGER 是项目管理者，需要查看团队所有任务（按项目区分）
	if agentID == "rd-manager" {
		query := s.db.Where("status IN ?", []string{"in_progress", "assigned", "blocked"})
		
		// 如果指定了项目，只查询该项目的任务
		if projectID != "" {
			query = query.Where("project_id = ?", projectID)
		}
		
		if err := query.Order("updated_at ASC").Find(&tasks).Error; err != nil {
			return nil, err
		}
	} else {
		// 其他 Agent 只查询自己的任务
		query := s.db.Where("assignee = ? AND status IN ?", agentID, []string{"in_progress", "assigned"})
		
		// 如果指定了项目，只查询该项目的任务
		if projectID != "" {
			query = query.Where("project_id = ?", projectID)
		}
		
		if err := query.Order("updated_at ASC").Find(&tasks).Error; err != nil {
			return nil, err
		}
	}
	
	return tasks, nil
}

// GetTeamTasksForManager 获取团队任务（供 RD_MANAGER 使用）
func (s *Service) GetTeamTasksForManager(projectID, status string) ([]common.Task, error) {
	var tasks []common.Task
	query := s.db
	
	if projectID != "" {
		query = query.Where("project_id = ?", projectID)
	}
	
	if status != "" {
		query = query.Where("status = ?", status)
	} else {
		// 默认查询活跃状态的任务
		query = query.Where("status IN ?", []string{"in_progress", "assigned", "blocked", "review"})
	}
	
	if err := query.Order("updated_at DESC").Find(&tasks).Error; err != nil {
		return nil, err
	}
	
	return tasks, nil
}

// SyncFeishuProgress 同步任务进度到飞书原通信渠道
func (s *Service) SyncFeishuProgress(taskID, agentID, progressMsg string) error {
	task, err := s.Get(taskID)
	if err != nil {
		return fmt.Errorf("task not found: %s", taskID)
	}
	
	// 获取通信渠道信息
	if task.Communication.ChannelID == "" {
		return fmt.Errorf("no communication channel for task %s", taskID)
	}
	
	// 构建进度消息
	content := fmt.Sprintf("📋 **任务进度更新**\n\n"+
		"**任务**: %s\n"+
		"**ID**: %s\n"+
		"**负责人**: @%s\n"+
		"**进度**: %.1f%%\n"+
		"**状态**: %s\n\n"+
		"**说明**:\n%s",
		task.Title, task.ID, task.Assignee, 
		task.Progress, task.Status, progressMsg)
	
	// 发送飞书消息
	if s.feishuSvc != nil && task.Communication.ChannelID != "" {
		err := s.feishuSvc.Send(feishu.SendRequest{
			AgentID:   agentID,
			ChannelID: task.Communication.ChannelID,
			Content:   content,
		})
		if err != nil {
			log.Printf("[task] Failed to send Feishu progress update: %v", err)
			return err
		}
		log.Printf("[task] Feishu progress sent to %s for task %s", task.Communication.ChannelID, taskID)
	}
	
	return nil
}

func isValidTransition(from, to string) bool {
	allowed, ok := validTransitions[from]
	if !ok {
		return false
	}
	for _, a := range allowed {
		if a == to {
			return true
		}
	}
	return false
}

type TaskQueryParams struct {
	ProjectID      string
	Assignee       string
	Status         string
	ParentTaskID   string
	IncludeSubtree bool
}
