import type { GoBridge } from "../go-bridge.js";
import type { ToolDefinition, ToolContext, CodeRepository } from "../types.js";

export function createProjectTool(bridge: GoBridge): ToolDefinition {
  return {
    name: "create_project",
    description: "Create a new project bound to a Feishu group. If group_id is not provided, it will be auto-extracted from the current session.",
    parameters: {
      type: "object",
      properties: {
        name: { type: "string", description: "Project name" },
        description: { type: "string", description: "Project description" },
        group_id: { type: "string", description: "Feishu group chat ID (oc_xxx). Optional - will be auto-detected from current session if not provided." },
        team_agents: { type: "array", items: { type: "string" }, description: "Agent IDs for the team" },
        tech_stack: { type: "array", items: { type: "string" }, description: "Tech stack tags" },
      },
      required: ["name"],
    },
    async execute(params: Record<string, any>, context: ToolContext): Promise<string> {
      try {
        // 自动从 sessionKey 中提取 group_id
        let groupId = params.group_id;
        if (!groupId && context?.sessionKey) {
          groupId = extractGroupIdFromSessionKey(context.sessionKey);
          console.log(`[collab] Auto-extracted group_id ${groupId} from sessionKey`);
        }
        
        if (!groupId) {
          return JSON.stringify({ 
            success: false, 
            error: "无法确定群聊ID。请提供 group_id 参数，或确保在群聊中执行此操作。",
            hint: "group_id 应该以 'oc_' 开头，如 'oc_e1b718336e2654760883e555c1c2e007'"
          });
        }

        // 如果没有提供 name，尝试从上下文中提取
        let projectName = params.name;
        if (!projectName && context) {
          projectName = extractProjectNameFromContext(context);
          if (projectName) {
            console.log(`[collab] Auto-extracted project_name "${projectName}" from context`);
          }
        }

        if (!projectName) {
          return JSON.stringify({ 
            success: false, 
            error: "无法确定项目名称。请提供 name 参数，或在消息中明确指定项目名称（如：项目名是：xxx）。",
            hint: "可以在消息中说：'项目名是：storage-system' 或 '创建项目 xxx'"
          });
        }

        const project = await bridge.createProject({
          name: projectName,
          description: params.description || "",
          group_id: groupId,
          team_agents: params.team_agents || [],
          tech_stack: params.tech_stack || [],
        });
        return JSON.stringify({ success: true, project_id: project.id, message: `Project "${projectName}" created and bound to group ${groupId}` });
      } catch (err: any) {
        return JSON.stringify({ success: false, error: err.message });
      }
    },
  };
}

// 从上下文中解析项目名称（从协作上下文块中提取）
function extractProjectNameFromContext(context: ToolContext): string | null {
  // 尝试从 prompt 或上下文中提取项目名称
  const prompt = context?.prompt || "";
  
  // 匹配多种格式：
  // 1. "项目名是：xxx" / "项目名是: xxx"
  // 2. "项目名称是：xxx" / "项目名称是: xxx"
  // 3. "当前项目: xxx" / "当前项目：xxx"
  // 4. "项目名称: xxx" / "项目名称：xxx"
  // 5. "创建项目 xxx"
  const patterns = [
    /项目名[称]?[是]?[:：]\s*([^\s,，。]+)/i,
    /当前项目[:：]\s*([^\s,，。]+)/i,
    /创建项目\s+([^\s,，。]+)/i,
    /project\s+name\s*[:：]\s*([^\s,，。]+)/i,
  ];
  
  for (const pattern of patterns) {
    const match = prompt.match(pattern);
    if (match && match[1]) {
      const name = match[1].trim();
      // 过滤掉一些常见的非项目名称词汇
      if (name && name.length > 1 && !['这个', '那个', '一个', '项目'].includes(name)) {
        return name;
      }
    }
  }
  
  return null;
}

// 从 sessionKey 中提取群 ID（如 agent:test-manager:feishu:group:oc_xxx）
function extractGroupIdFromSessionKey(sessionKey: string): string | null {
  if (!sessionKey || typeof sessionKey !== "string") return null;
  const parts = sessionKey.split(":");
  for (const part of parts) {
    if (part.startsWith("oc_")) return part;
  }
  return null;
}

export function createSaveDecisionTool(bridge: GoBridge): ToolDefinition {
  return {
    name: "save_decision",
    description: "Save an important project decision, technical choice, lesson learned, or user directive to structured memory.",
    parameters: {
      type: "object",
      properties: {
        project_id: { type: "string", description: "Project ID" },
        category: {
          type: "string",
          enum: ["decision", "tech_choice", "lesson", "architecture", "user_directive"],
          description: "Memory category",
        },
        content: { type: "string", description: "Memory content" },
        pinned: { type: "boolean", description: "Pin to always include in context" },
      },
      required: ["project_id", "category", "content"],
    },
    async execute(params: Record<string, any>, context: ToolContext): Promise<string> {
      try {
        await bridge.saveDecision(params.project_id, {
          category: params.category,
          content: params.content,
          pinned: params.pinned || false,
          created_by: context.agentId,
        } as any);
        return JSON.stringify({ success: true, message: `${params.category} memory saved` });
      } catch (err: any) {
        return JSON.stringify({ success: false, error: err.message });
      }
    },
  };
}

export function createQueryProjectMemoryTool(bridge: GoBridge): ToolDefinition {
  return {
    name: "query_project_memory",
    description: "Search project memories by keyword or category.",
    parameters: {
      type: "object",
      properties: {
        project_id: { type: "string", description: "Project ID" },
        query: { type: "string", description: "Search keywords" },
        category: {
          type: "string",
          enum: ["decision", "tech_choice", "lesson", "architecture", "user_directive"],
          description: "Filter by category",
        },
      },
      required: ["project_id"],
    },
    async execute(params: Record<string, any>): Promise<string> {
      try {
        const memories = await bridge.queryMemory(
          params.project_id,
          params.query || "",
          params.category
        );
        return JSON.stringify({ success: true, count: memories.length, memories: memories.slice(0, 10) });
      } catch (err: any) {
        return JSON.stringify({ success: false, error: err.message });
      }
    },
  };
}

export function createQueryProjectInfoTool(bridge: GoBridge): ToolDefinition {
  return {
    name: "query_project_info",
    description: "查询项目的基本信息，包括仓库路径、文档目录等。当需要保存文件到项目仓库时使用此工具。",
    parameters: {
      type: "object",
      properties: {
        project_id: { type: "string", description: "Project ID (可选，不提供则自动使用系统中的项目)" },
      },
      required: [],
    },
    async execute(params: Record<string, any>, context: ToolContext): Promise<string> {
      try {
        // 从协作上下文中提取项目ID
        let projectId = params.project_id;
        
        // 如果参数中没有，尝试从上下文中获取
        if (!projectId) {
          // 1. 尝试从 context.projectId 获取
          if (context?.projectId) {
            projectId = context.projectId;
            console.log(`[collab] Using projectId from context: ${projectId}`);
          }
          // 2. 尝试从 sessionKey 中提取群 ID 查询
          else if (context?.sessionKey) {
            const groupId = extractGroupIdFromSessionKey(context.sessionKey);
            if (groupId) {
              try {
                const result = await bridge.getProjectByGroup(groupId);
                if (result && result.id) {
                  projectId = result.id;
                  console.log(`[collab] Auto-filled project_id ${projectId} from group ${groupId}`);
                }
              } catch (err) {
                console.log(`[collab] No project bound to group ${groupId}`);
              }
            }
          }
          // 3. 尝试从 channelId 查询（如果是群 ID）
          else if (context?.channelId?.startsWith("oc_")) {
            try {
              const result = await bridge.getProjectByGroup(context.channelId);
              if (result && result.id) {
                projectId = result.id;
                console.log(`[collab] Auto-filled project_id ${projectId} from channelId ${context.channelId}`);
              }
            } catch (err) {
              console.log(`[collab] No project bound to group ${context.channelId}`);
            }
          }
        }
        
        if (!projectId) {
          return JSON.stringify({ 
            success: false, 
            error: "项目隔离验证失败：当前群聊未绑定任何项目，无法执行项目相关操作。",
            hint: "请先创建项目并绑定到当前群聊，或联系管理员配置项目。",
            code: "PROJECT_ISOLATION_VIOLATION"
          });
        }
        
        // 项目隔离验证：确保当前群聊有权限访问该项目
        if (context?.channelId?.startsWith("oc_")) {
          try {
            const boundProject = await bridge.getProjectByGroup(context.channelId);
            if (!boundProject || boundProject.id !== projectId) {
              return JSON.stringify({
                success: false,
                error: `项目隔离验证失败：当前群聊绑定的项目是 '${boundProject?.name || "无"}'，无法操作项目 '${projectId}'。`,
                hint: "每个群聊只能操作自己绑定的项目，不能跨项目操作。",
                code: "PROJECT_ISOLATION_VIOLATION",
                current_project: boundProject?.name || null,
                requested_project: projectId
              });
            }
          } catch (err) {
            // 无法验证项目绑定关系，拒绝操作
            return JSON.stringify({
              success: false,
              error: "项目隔离验证失败：无法验证当前群聊的项目绑定关系。",
              hint: "请确保群聊已正确绑定项目。",
              code: "PROJECT_ISOLATION_VIOLATION"
            });
          }
        }
        
        const project = await bridge.getProject(projectId);
        if (!project) {
          return JSON.stringify({ success: false, error: "Project not found" });
        }
        
        // 构建文档目录路径
        const docsBaseDir = project.docs_base_dir || "/tmp/docs";
        const docPaths = {
          designs: `${docsBaseDir}/${project.id}/designs`,   // 功能设计文档
          research: `${docsBaseDir}/${project.id}/research`, // 调研分析报告
          system: `${docsBaseDir}/${project.id}/system`,     // 模块实现文档
          reports: `${docsBaseDir}/${project.id}/reports`,   // AI 任务汇总报告
        };
        
        // 获取主代码仓库
        const mainRepo = project.repositories?.code_repos?.find((r: CodeRepository) => r.type === "main") 
                      || project.repositories?.code_repos?.[0];
        
        return JSON.stringify({
          success: true,
          project: {
            id: project.id,
            name: project.name,
            docs_base_dir: docsBaseDir,
            doc_paths: docPaths,
            main_code_repo: mainRepo || null,
            all_code_repos: project.repositories?.code_repos || [],
            reference_repos: project.repositories?.reference_repos || [],
          },
          usage: {
            save_design: `设计文档 → ${docPaths.designs}/<文档名>.md`,
            save_research: `调研报告 → ${docPaths.research}/<报告名>.md`,
            save_system: `模块文档 → ${docPaths.system}/<模块名>.md`,
            save_report: `汇总报告 → ${docPaths.reports}/<报告名>.md`,
            save_code: mainRepo ? `源代码 → ${mainRepo.local_path}/<模块>/<文件>.ts` : "未配置代码仓库",
          },
          guidance: [
            "所有路径都是绝对路径，直接使用即可",
            "保存文件前，先调用 save_artifact 工具将交付物保存到数据库",
            "如果路径不存在或配置有误，会收到错误提示，请引导用户修正",
          ],
        });
      } catch (err: any) {
        return JSON.stringify({ success: false, error: err.message });
      }
    },
  };
}
