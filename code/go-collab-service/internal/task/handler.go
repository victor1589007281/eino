package task

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/openclaw-collab/go-collab-service/internal/common"
)

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

func (h *Handler) RegisterRoutes(r *gin.RouterGroup) {
	g := r.Group("/tasks")
	g.POST("", h.CreateTask)
	g.PATCH("/:id", h.UpdateTask)
	g.GET("/:id", h.GetTask)
	g.GET("/:id/tree", h.GetTree)
	g.GET("/:id/ancestors", h.GetAncestors)
	g.GET("", h.QueryTasks)
	g.POST("/:id/activities", h.AddActivity)
	g.GET("/:id/activities", h.GetActivities)
	g.POST("/:id/artifacts", h.SaveArtifact)
	g.GET("/:id/artifacts", h.GetArtifacts)
	g.POST("/:id/heartbeat", h.Heartbeat)
	g.GET("/:id/progress", h.GetProgress)
	g.POST("/notify-assigned", h.NotifyAssigned)
	g.POST("/my-tasks", h.GetMyTasks)
	g.POST("/:id/sync-feishu", h.SyncFeishu)
}

func (h *Handler) CreateTask(c *gin.Context) {
	var t common.Task
	if err := c.ShouldBindJSON(&t); err != nil {
		common.ErrorResponse(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.svc.Create(&t); err != nil {
		common.ErrorResponse(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, t)
}

func (h *Handler) UpdateTask(c *gin.Context) {
	id := c.Param("id")
	var body map[string]interface{}
	if err := c.ShouldBindJSON(&body); err != nil {
		common.ErrorResponse(c, http.StatusBadRequest, err.Error())
		return
	}

	if status, ok := body["status"].(string); ok {
		delete(body, "status")
		if err := h.svc.UpdateStatus(id, status, body); err != nil {
			common.ErrorResponse(c, http.StatusBadRequest, err.Error())
			return
		}
	} else {
		if err := h.svc.Update(id, body); err != nil {
			common.ErrorResponse(c, http.StatusInternalServerError, err.Error())
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"status": "updated"})
}

func (h *Handler) GetTask(c *gin.Context) {
	id := c.Param("id")
	t, err := h.svc.Get(id)
	if err != nil {
		common.ErrorResponse(c, http.StatusNotFound, "task not found")
		return
	}
	c.JSON(http.StatusOK, t)
}

func (h *Handler) GetTree(c *gin.Context) {
	id := c.Param("id")
	tasks, err := h.svc.GetTree(id)
	if err != nil {
		common.ErrorResponse(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"tasks": tasks})
}

func (h *Handler) GetAncestors(c *gin.Context) {
	id := c.Param("id")
	ancestors, err := h.svc.GetAncestors(id)
	if err != nil {
		common.ErrorResponse(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"ancestors": ancestors})
}

func (h *Handler) QueryTasks(c *gin.Context) {
	params := TaskQueryParams{
		ProjectID:      c.Query("project_id"),
		Assignee:       c.Query("assignee"),
		Status:         c.Query("status"),
		ParentTaskID:   c.Query("parent_task_id"),
		IncludeSubtree: c.Query("include_subtree") == "true",
	}
	tasks, err := h.svc.Query(params)
	if err != nil {
		common.ErrorResponse(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"tasks": tasks})
}

func (h *Handler) AddActivity(c *gin.Context) {
	taskID := c.Param("id")
	var body struct {
		Type    string `json:"type" binding:"required"`
		ActorID string `json:"actor_id"`
		Content string `json:"content"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		common.ErrorResponse(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.svc.AddActivity(taskID, body.Type, body.ActorID, body.Content); err != nil {
		common.ErrorResponse(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, gin.H{"status": "created"})
}

func (h *Handler) GetActivities(c *gin.Context) {
	taskID := c.Param("id")
	activities, err := h.svc.GetActivities(taskID)
	if err != nil {
		common.ErrorResponse(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"activities": activities})
}

func (h *Handler) SaveArtifact(c *gin.Context) {
	taskID := c.Param("id")
	var a common.Artifact
	if err := c.ShouldBindJSON(&a); err != nil {
		common.ErrorResponse(c, http.StatusBadRequest, err.Error())
		return
	}
	a.TaskID = taskID
	if err := h.svc.SaveArtifact(&a); err != nil {
		common.ErrorResponse(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, a)
}

func (h *Handler) GetArtifacts(c *gin.Context) {
	taskID := c.Param("id")
	artifacts, err := h.svc.GetArtifacts(taskID)
	if err != nil {
		common.ErrorResponse(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"artifacts": artifacts})
}

// Heartbeat 接收 agent 的心跳汇报，更新任务进度
func (h *Handler) Heartbeat(c *gin.Context) {
	taskID := c.Param("id")
	var body struct {
		AgentID     string  `json:"agent_id" binding:"required"`
		Progress    float64 `json:"progress"`    // 0-100 的进度百分比
		Status      string  `json:"status"`      // 当前状态
		Message     string  `json:"message"`     // 进度描述
		SubtaskCount int    `json:"subtask_count"` // 子任务数量
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		common.ErrorResponse(c, http.StatusBadRequest, err.Error())
		return
	}

	if err := h.svc.UpdateHeartbeat(taskID, body.AgentID, body.Progress, body.Status, body.Message, body.SubtaskCount); err != nil {
		common.ErrorResponse(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "heartbeat received"})
}

// GetProgress 获取任务的进度信息
func (h *Handler) GetProgress(c *gin.Context) {
	taskID := c.Param("id")
	progress, err := h.svc.GetProgress(taskID)
	if err != nil {
		common.ErrorResponse(c, http.StatusNotFound, err.Error())
		return
	}
	c.JSON(http.StatusOK, progress)
}

// NotifyAssigned 任务分派通知（ACK机制）
func (h *Handler) NotifyAssigned(c *gin.Context) {
	var body struct {
		TaskID    string `json:"task_id" binding:"required"`
		Assignee  string `json:"assignee" binding:"required"`
		Title     string `json:"title" binding:"required"`
		ChannelID string `json:"channel_id"`
		ProjectID string `json:"project_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		common.ErrorResponse(c, http.StatusBadRequest, err.Error())
		return
	}

	// 触发 ACK 通知
	if err := h.svc.SendAssignmentACK(body.TaskID, body.Assignee, body.Title, body.ChannelID, body.ProjectID); err != nil {
		common.ErrorResponse(c, http.StatusInternalServerError, err.Error())
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status": "ack_sent",
		"message": fmt.Sprintf("ACK notification sent to %s for task %s", body.Assignee, body.TaskID),
	})
}

// GetMyTasks 查询指定 agent 的任务列表（用于 Cron 定期查询）
// 对于 RD_MANAGER，返回团队所有任务；对于其他 Agent，只返回自己的任务
// 自动关联查询项目表，返回 group_id 信息
func (h *Handler) GetMyTasks(c *gin.Context) {
	var body struct {
		AgentID   string `json:"agent_id" binding:"required"`
		Status    string `json:"status"`     // 可选：筛选状态
		ProjectID string `json:"project_id"` // 可选：筛选项目
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		common.ErrorResponse(c, http.StatusBadRequest, err.Error())
		return
	}

	var tasks interface{}
	var err error

	// RD_MANAGER 是项目管理者，需要查看团队所有任务
	if body.AgentID == "rd-manager" {
		tasks, err = h.svc.GetTeamTasksForManager(body.ProjectID, body.Status)
	} else {
		tasks, err = h.svc.GetTasksByAssignee(body.AgentID, body.Status, body.ProjectID)
	}

	if err != nil {
		common.ErrorResponse(c, http.StatusInternalServerError, err.Error())
		return
	}

	// 关联查询项目表，为每个任务添加 group_id 信息
	taskList, ok := tasks.([]common.Task)
	if ok {
		for i := range taskList {
			if taskList[i].ProjectID != "" {
				project, err := h.svc.GetProjectByID(taskList[i].ProjectID)
				if err == nil && project.GroupID != "" {
					// 在 communication 中添加 group_id
					taskList[i].Communication.GroupID = project.GroupID
				}
			}
		}
		tasks = taskList
	}

	c.JSON(http.StatusOK, gin.H{
		"tasks": tasks,
		"count": len(tasks.([]common.Task)),
		"agent_id": body.AgentID,
		"is_manager": body.AgentID == "rd-manager",
	})
}

// SyncFeishu 同步任务进度到飞书原通信渠道
func (h *Handler) SyncFeishu(c *gin.Context) {
	taskID := c.Param("id")
	var body struct {
		AgentID     string `json:"agent_id" binding:"required"`
		ProgressMsg string `json:"progress_msg"` // 进度描述
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		common.ErrorResponse(c, http.StatusBadRequest, err.Error())
		return
	}

	if err := h.svc.SyncFeishuProgress(taskID, body.AgentID, body.ProgressMsg); err != nil {
		common.ErrorResponse(c, http.StatusInternalServerError, err.Error())
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "synced",
		"message": fmt.Sprintf("Progress synced to Feishu for task %s", taskID),
	})
}
