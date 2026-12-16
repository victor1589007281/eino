package scheduler

import (
	"fmt"
	"log"
	"time"

	"github.com/openclaw-collab/go-collab-service/internal/common"
	"github.com/openclaw-collab/go-collab-service/internal/feishu"
	"github.com/openclaw-collab/go-collab-service/internal/registry"
	"github.com/openclaw-collab/go-collab-service/internal/task"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
)

type Service struct {
	db          *gorm.DB
	taskSvc     *task.Service
	registrySvc *registry.Service
	feishuSvc   *feishu.Service
	cron        *cron.Cron
}

func NewService(db *gorm.DB, taskSvc *task.Service, registrySvc *registry.Service, feishuSvc *feishu.Service) *Service {
	return &Service{
		db:          db,
		taskSvc:     taskSvc,
		registrySvc: registrySvc,
		feishuSvc:   feishuSvc,
		cron:        cron.New(),
	}
}

func (s *Service) Start() {
	s.cron.AddFunc("@every 5m", s.checkStuckTasks)
	s.cron.AddFunc("@every 10m", s.checkAgentHealth)
	s.cron.AddFunc("@every 30m", s.cleanupStaleSubagents)
	// 研发经理扫描所有项目任务（每 30 分钟）
	s.cron.AddFunc("@every 30m", s.scanAllProjects)
	// 督促 Agent 更新任务进度（每 15 分钟）
	s.cron.AddFunc("@every 15m", s.promptAgentProgress)
	s.cron.Start()
	log.Println("[scheduler] Started cron jobs")
}

func (s *Service) Stop() {
	s.cron.Stop()
	log.Println("[scheduler] Stopped cron jobs")
}

func (s *Service) checkStuckTasks() {
	stuck, err := s.taskSvc.FindStuckTasks(30 * time.Minute)
	if err != nil {
		log.Printf("[scheduler] Error finding stuck tasks: %v", err)
		return
	}

	for _, t := range stuck {
		log.Printf("[scheduler] Stuck task: %s (assignee: %s, since: %v)", t.ID, t.Assignee, t.UpdatedAt)
		s.taskSvc.AddActivity(t.ID, "comment", "scheduler",
			"⚠️ Task stuck for 30+ minutes without update")

		// Notify via Feishu
		s.feishuSvc.Send(feishu.SendRequest{
			AgentID:   "system",
			ChannelID: s.findProjectGroup(t.ProjectID),
			Content:   "⚠️ 任务超时预警\n任务: " + t.Title + "\n负责人: " + t.Assignee + "\n已停滞 30+ 分钟",
		})
	}
}

func (s *Service) checkAgentHealth() {
	agents, err := s.registrySvc.List("", "")
	if err != nil {
		log.Printf("[scheduler] Error listing agents: %v", err)
		return
	}

	threshold := time.Now().Add(-15 * time.Minute).Unix()
	for _, a := range agents {
		if a.Status != "offline" && a.LastActiveAt < threshold {
			log.Printf("[scheduler] Agent %s inactive since %v", a.ID, time.Unix(a.LastActiveAt, 0))
			s.registrySvc.UpdateStatus(a.ID, "offline")
		}
	}
}

func (s *Service) cleanupStaleSubagents() {
	var stale []common.AgentRecord
	threshold := time.Now().Add(-2 * time.Hour).Unix()
	s.db.Where("is_subagent = ? AND last_active_at < ?", true, threshold).Find(&stale)

	for _, sub := range stale {
		log.Printf("[scheduler] Cleaning stale subagent: %s (parent: %s)", sub.ID, sub.ParentAgent)
		s.db.Delete(&sub)
	}
}

func (s *Service) findProjectGroup(projectID string) string {
	var p common.Project
	if err := s.db.First(&p, "id = ?", projectID).Error; err != nil {
		return ""
	}
	return p.GroupID
}

// scanAllProjects 扫描所有项目任务，供研发经理跟进安排
func (s *Service) scanAllProjects() {
	log.Println("[scheduler] Scanning all projects for RD manager...")
	
	// 获取所有活跃项目
	var projects []common.Project
	if err := s.db.Where("status = ?", "active").Find(&projects).Error; err != nil {
		log.Printf("[scheduler] Error listing projects: %v", err)
		return
	}
	
	for _, proj := range projects {
		// 获取项目任务统计
		stats := s.taskSvc.GetStats(proj.ID)
		
		// 查询阻塞和错误的任务
		blockedTasks, _ := s.taskSvc.Query(task.TaskQueryParams{
			ProjectID: proj.ID,
			Status:    "blocked",
		})
		
		errorTasks, _ := s.taskSvc.Query(task.TaskQueryParams{
			ProjectID: proj.ID,
			Status:    "error",
		})
		
		// 查询进行中的任务
		inProgressTasks, _ := s.taskSvc.Query(task.TaskQueryParams{
			ProjectID: proj.ID,
			Status:    "in_progress",
		})
		
		// 生成项目报告
		report := s.generateProjectReport(&proj, stats, inProgressTasks, blockedTasks, errorTasks)
		
		// 发送到项目群
		if proj.GroupID != "" {
			s.feishuSvc.Send(feishu.SendRequest{
				AgentID:   "rd-manager",
				ChannelID: proj.GroupID,
				Content:   report,
			})
			log.Printf("[scheduler] Sent project report to %s (%s)", proj.Name, proj.GroupID)
		}
	}
}

// promptAgentProgress 督促 Agent 更新任务进度
func (s *Service) promptAgentProgress() {
	log.Println("[scheduler] Prompting agents for task progress...")
	
	// 查询超过 15 分钟未更新的任务
	staleTasks, err := s.taskSvc.FindStaleTasks(15 * time.Minute)
	if err != nil {
		log.Printf("[scheduler] Error finding stale tasks: %v", err)
		return
	}
	
	// 按 Agent 分组
	agentTasks := make(map[string][]common.Task)
	for _, t := range staleTasks {
		if t.Assignee != "" {
			agentTasks[t.Assignee] = append(agentTasks[t.Assignee], t)
		}
	}
	
	// 通知每个 Agent
	for agentID, tasks := range agentTasks {
		// 获取 Agent 信息
		var agent common.AgentRecord
		if err := s.db.First(&agent, "id = ?", agentID).Error; err != nil {
			continue
		}
		
		// 构建提醒消息
		message := buildProgressPrompt(agentID, tasks)
		
		// 发送到 Agent 所在的群组
		for _, task := range tasks {
			if task.ProjectID != "" {
				groupID := s.findProjectGroup(task.ProjectID)
				if groupID != "" {
					s.feishuSvc.Send(feishu.SendRequest{
						AgentID:   agentID,
						ChannelID: groupID,
						Content:   message,
					})
					log.Printf("[scheduler] Sent progress prompt to %s for project %s", agentID, task.ProjectID)
					break // 每个 Agent 只发送一次
				}
			}
		}
	}
}

// generateProjectReport 生成项目报告
func (s *Service) generateProjectReport(
	proj *common.Project,
	stats common.TaskStats,
	inProgress, blocked, errorTasks []common.Task,
) string {
	report := fmt.Sprintf("📊 **项目进度报告** - %s\n", proj.Name)
	report += fmt.Sprintf("统计时间：%s\n\n", time.Now().Format("2006-01-02 15:04"))
	
	// 总体统计
	report += "**总体进度:**\n"
	report += fmt.Sprintf("- 总任务数：%d\n", stats.Total)
	report += fmt.Sprintf("- 进行中：%d\n", stats.InProgress)
	report += fmt.Sprintf("- 已完成：%d\n", stats.Completed)
	report += fmt.Sprintf("- 阻塞：%d\n", stats.Blocked)
	report += fmt.Sprintf("- 待审查：%d\n\n", stats.Review)
	
	// 阻塞任务
	if len(blocked) > 0 {
		report += "⚠️ **阻塞任务:**\n"
		for _, t := range blocked {
			reason := ""
			if t.BlockReason != nil {
				reason = *t.BlockReason
			}
			report += fmt.Sprintf("- [%s](%s) - %s\n  原因：%s\n", t.ID, t.Title, t.Assignee, reason)
		}
		report += "\n"
	}
	
	// 错误任务
	if len(errorTasks) > 0 {
		report += "❌ **错误任务:**\n"
		for _, t := range errorTasks {
			info := ""
			if t.ErrorInfo != nil {
				info = *t.ErrorInfo
			}
			report += fmt.Sprintf("- [%s](%s) - %s\n  错误：%s\n", t.ID, t.Title, t.Assignee, info)
		}
		report += "\n"
	}
	
	// 进行中的任务
	if len(inProgress) > 0 {
		report += "🔄 **进行中的任务:**\n"
		for _, t := range inProgress {
			report += fmt.Sprintf("- [%s](%s) - %s (负责人：%s)\n", t.ID, t.Title, t.Status, t.Assignee)
		}
		report += "\n"
	}
	
	// 建议
	if stats.Blocked > 0 || len(errorTasks) > 0 {
		report += "💡 **建议:**\n"
		report += "- 优先解决阻塞任务，协调资源\n"
		report += "- 检查错误任务，提供技术支持\n"
		report += "- 关注长时间未更新的任务\n"
	}
	
	return report
}

// buildProgressPrompt 构建进度督促消息
func buildProgressPrompt(agentID string, tasks []common.Task) string {
	message := fmt.Sprintf("⏰ **任务进度提醒** - @%s\n\n", agentID)
	message += "以下任务超过 15 分钟未更新进度，请及时汇报:\n\n"
	
	for _, t := range tasks {
		message += fmt.Sprintf("- **%s**: %s\n", t.ID, t.Title)
		message += fmt.Sprintf("  状态：%s | 最后更新：%s\n", t.Status, t.UpdatedAt.Format("15:04"))
		
		if t.BlockReason != nil {
			message += fmt.Sprintf("  阻塞原因：%s\n", *t.BlockReason)
		}
	}
	
	message += "\n请尽快使用 `task_heartbeat` 工具汇报进度！\n"
	message += "如无进展或遇到阻塞，请在群中说明情况并寻求协助。"
	
	return message
}
