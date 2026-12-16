import type { GoBridge } from "../go-bridge.js";
import type { ToolDefinition, ToolContext } from "../types.js";
import { getSessionChannel } from "../hooks/before-tool-call.js";

export function createTaskTool(bridge: GoBridge): ToolDefinition {
  return {
    name: "create_task",
    description: "Create a new task with title, description, assignee, priority, and dependencies. If project_id is not provided but the message is from a group chat with bound project, it will be auto-filled.",
    parameters: {
      type: "object",
      properties: {
        project_id: { type: "string", description: "Project ID (optional if from bound group chat)" },
        title: { type: "string", description: "Task title" },
        description: { type: "string", description: "Detailed description" },
        assignee: { type: "string", description: "Agent ID to assign" },
        priority: { type: "string", enum: ["P0", "P1", "P2", "P3"], description: "Priority level" },
        parent_id: { type: "string", description: "Parent task ID for subtasks" },
        depends_on: { type: "array", items: { type: "string" }, description: "IDs of dependent tasks" },
        topology: { type: "string", enum: ["pipeline", "fanout", "fanin", "review", "free"], description: "Execution pattern" },
        deliverable: { type: "string", description: "Expected deliverable" },
        acceptance: { type: "string", description: "Acceptance criteria" },
      },
      required: ["title", "assignee"],
    },
    async execute(params: Record<string, any>, context: ToolContext): Promise<string> {
      try {
        if (!params.title) {
          return JSON.stringify({ success: false, error: "Missing required field: title" });
        }
        if (!params.assignee) {
          return JSON.stringify({ success: false, error: "Missing required field: assignee" });
        }

        let projectId = params.project_id;
        const channelId = context.channelId || getSessionChannel(context.sessionKey);
        if (!projectId && channelId?.startsWith("oc_")) {
          try {
            const result = await bridge.getProjectByGroup(channelId);
            // API 直接返回项目对象，不是嵌套格式
            if (result && result.id) {
              projectId = result.id;
              console.log(`[collab] Auto-filled project_id ${projectId} for group ${channelId}`);
            }
          } catch (err) {
            console.log(`[collab] No project bound to group ${channelId}`);
          }
        }

        // 提取通信渠道信息
        const communication = {
          channel_type: "feishu",
          channel_id: channelId || "",
          bot_app_id: context.agentId || "",
          thread_id: "",
          message_id: "",
        };

        const task = await bridge.createTask({
          project_id: projectId || "",
          title: params.title,
          description: params.description || "",
          assignee: params.assignee,
          assigned_by: context.agentId,
          priority: params.priority || "P2",
          parent_id: params.parent_id,
          depends_on: params.depends_on || [],
          topology: params.topology || "free",
          deliverable: params.deliverable || "",
          acceptance: params.acceptance || "",
          status: "assigned",
          communication,
        });

        // 触发 ACK 机制：通知被分派的 agent
        try {
          await bridge.notifyTaskAssigned({
            task_id: task.id,
            assignee: params.assignee,
            title: params.title,
            channel_id: channelId || "",
            project_id: projectId || "",
          });
        } catch (ackErr) {
          console.log(`[collab] Failed to send ACK notification: ${ackErr}`);
        }

        return JSON.stringify({ success: true, task_id: task.id, message: `Task ${task.id} created and assigned to ${params.assignee}`, ack_sent: true });
      } catch (err: any) {
        return JSON.stringify({ success: false, error: err.message });
      }
    },
  };
}

export function createUpdateTaskTool(bridge: GoBridge): ToolDefinition {
  return {
    name: "update_task",
    description: "Update an existing task status, result, or other fields.",
    parameters: {
      type: "object",
      properties: {
        task_id: { type: "string", description: "Task ID to update" },
        status: { type: "string", enum: ["in_progress", "blocked", "review", "completed", "error", "paused"], description: "New status" },
        result: { type: "string", description: "Task result or output" },
        block_reason: { type: "string", description: "Reason for blocking" },
        error_info: { type: "string", description: "Error information" },
      },
      required: ["task_id"],
    },
    async execute(params: Record<string, any>, context: ToolContext): Promise<string> {
      try {
        const fields: Record<string, any> = {};
        if (params.result) fields.result = params.result;
        if (params.block_reason) fields.block_reason = params.block_reason;
        if (params.error_info) fields.error_info = params.error_info;
        if (params.status) fields.status = params.status;

        await bridge.updateTask(params.task_id, fields);
        return JSON.stringify({ success: true, message: `Task ${params.task_id} updated` });
      } catch (err: any) {
        return JSON.stringify({ success: false, error: err.message });
      }
    },
  };
}

export function createQueryTasksTool(bridge: GoBridge): ToolDefinition {
  return {
    name: "query_tasks",
    description: "Query tasks by project, assignee, status, or parent task.",
    parameters: {
      type: "object",
      properties: {
        project_id: { type: "string", description: "Filter by project" },
        assignee: { type: "string", description: "Filter by assignee agent ID" },
        status: { type: "string", description: "Filter by status" },
        parent_task_id: { type: "string", description: "Filter by parent task" },
        include_subtree: { type: "boolean", description: "Include full subtree" },
      },
    },
    async execute(params: Record<string, any>): Promise<string> {
      try {
        const queryParams: Record<string, string> = {};
        if (params.project_id) queryParams.project_id = params.project_id;
        if (params.assignee) queryParams.assignee = params.assignee;
        if (params.status) queryParams.status = params.status;
        if (params.parent_task_id) queryParams.parent_task_id = params.parent_task_id;
        if (params.include_subtree) queryParams.include_subtree = "true";

        const tasks = await bridge.queryTasks(queryParams);
        return JSON.stringify({ success: true, count: tasks.length, tasks: tasks.slice(0, 20) });
      } catch (err: any) {
        return JSON.stringify({ success: false, error: err.message });
      }
    },
  };
}

export function createSaveArtifactTool(bridge: GoBridge): ToolDefinition {
  return {
    name: "save_artifact",
    description: "Save a task artifact (document, code, config, test report).",
    parameters: {
      type: "object",
      properties: {
        task_id: { type: "string", description: "Associated task ID" },
        project_id: { type: "string", description: "Project ID" },
        name: { type: "string", description: "Artifact name" },
        type: { type: "string", enum: ["document", "code", "config", "test_report"], description: "Artifact type" },
        content: { type: "string", description: "Artifact content" },
      },
      required: ["task_id", "name", "type", "content"],
    },
    async execute(params: Record<string, any>, context: ToolContext): Promise<string> {
      try {
        await bridge.saveArtifact(params.task_id, {
          project_id: params.project_id || "",
          name: params.name,
          type: params.type,
          content: params.content,
          created_by: context.agentId,
        });
        return JSON.stringify({ success: true, message: `Artifact "${params.name}" saved` });
      } catch (err: any) {
        return JSON.stringify({ success: false, error: err.message });
      }
    },
  };
}

export function createTaskHeartbeatTool(bridge: GoBridge): ToolDefinition {
  return {
    name: "task_heartbeat",
    description: "Report task progress heartbeat. Agents should call this periodically (every 1-2 minutes) while working on a task to report progress and prevent the task from being marked as stuck.",
    parameters: {
      type: "object",
      properties: {
        task_id: { type: "string", description: "Task ID being worked on" },
        progress: { type: "number", description: "Progress percentage (0-100)" },
        status: { type: "string", enum: ["in_progress", "blocked", "review"], description: "Current task status" },
        message: { type: "string", description: "Progress description or current step" },
        subtask_count: { type: "number", description: "Number of subtasks created" },
      },
      required: ["task_id"],
    },
    async execute(params: Record<string, any>, context: ToolContext): Promise<string> {
      try {
        const result = await bridge.taskHeartbeat(params.task_id, {
          agent_id: context.agentId,
          progress: params.progress || 0,
          status: params.status || "in_progress",
          message: params.message || "",
          subtask_count: params.subtask_count || 0,
        });
        return JSON.stringify({ success: true, message: "Heartbeat recorded", data: result });
      } catch (err: any) {
        return JSON.stringify({ success: false, error: err.message });
      }
    },
  };
}

export function createGetTaskProgressTool(bridge: GoBridge): ToolDefinition {
  return {
    name: "get_task_progress",
    description: "Get detailed progress information for a task including completion percentage, subtask status, and last heartbeat time.",
    parameters: {
      type: "object",
      properties: {
        task_id: { type: "string", description: "Task ID to query" },
      },
      required: ["task_id"],
    },
    async execute(params: Record<string, any>): Promise<string> {
      try {
        const progress = await bridge.getTaskProgress(params.task_id);
        return JSON.stringify({ success: true, progress });
      } catch (err: any) {
        return JSON.stringify({ success: false, error: err.message });
      }
    },
  };
}
