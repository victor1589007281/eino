import type { GoBridge } from "../go-bridge.js";
import type {
  BeforeAgentStartEvent,
  BeforeAgentStartResult,
  CollabContext,
  Task,
  AgentRecord,
  AgentExperience,
  ProjectMemory,
} from "../types.js";
import { buildBudgetedContext } from "./context-budget.js";

export function createBeforeAgentStartHook(bridge: GoBridge, maxTokens?: number) {
  return async (event: BeforeAgentStartEvent, context: { channelId?: string; sessionKey?: string; agentId?: string }): Promise<BeforeAgentStartResult> => {
    console.log("[collab][before_agent_start] event:", JSON.stringify(event));
    console.log("[collab][before_agent_start] context:", JSON.stringify(context));
    
    // 从 context 中获取参数（OpenClaw 将参数放在 context 中）
    const agentId = context?.agentId || event?.agentId;
    const sessionKey = context?.sessionKey || event?.sessionKey;
    
    if (!agentId || !sessionKey) {
      console.log("[collab][before_agent_start] Missing agentId or sessionKey, skipping");
      return {};
    }
    
    // 从 sessionKey 中提取群 ID（如 agent:architect:feishu:group:oc_xxx）
    console.log("[collab][before_agent_start] sessionKey:", sessionKey);
    let groupId = extractGroupIdFromSessionKey(sessionKey);
    console.log("[collab][before_agent_start] extracted groupId from sessionKey:", groupId);
    
    // 判断是否为 Cron 任务（通过 sessionKey 判断）
    const isCronTrigger = sessionKey?.includes(':cron:');
    console.log("[collab][before_agent_start] isCronTrigger:", isCronTrigger);
    
    // 对于 Cron 任务，允许 groupId 为空，后续从任务中获取
    if (!groupId && !isCronTrigger) {
      // 不是飞书群聊，不加载项目上下文
      console.log("[collab][before_agent_start] No group ID in sessionKey and not a cron task, skipping");
      return {};
    }
    
    // 如果有 groupId，尝试查询项目
    let projectId: string | null = null;
    if (groupId) {
      const projectResult = await getProjectIdByGroup(bridge, groupId);
      if (!projectResult) {
        // 群聊没有绑定项目
        console.log("[collab][before_agent_start] No project bound to group:", groupId);
        return {};
      }
      projectId = projectResult;
      console.log("[collab][before_agent_start] projectId from group:", projectId);
    } else {
      // Cron 任务且无 groupId，后续从任务中获取
      console.log("[collab][before_agent_start] Cron task without groupId, will extract from tasks later");
    }

    // 构建返回的 context
    const returnContext: any = {
      projectId: projectId || undefined,
      channelId: groupId || undefined,
    };
    
    // 如果是 Cron 任务且没有 groupId，提示 Agent 从任务中获取
    if (isCronTrigger && !groupId) {
      returnContext.note = `Cron 任务获取群组 ID 的方法：
1. 调用 query_tasks(assignee: "${agentId}", status: "in_progress") 查询任务
2. 对于每个任务，按优先级获取群组 ID：
   a. 首选：task.communication.channel_id（如果有，直接使用）
   b. 备选：通过 task.project_id 调用 query_project_info 获取项目的 group_id
3. 使用获取到的群组 ID 发送飞书消息`;
    }

    // 只有 projectId 存在时才获取完整上下文
    const ctx = projectId ? await bridge.getContext(projectId, agentId) : null;
    if (!ctx) {
      return {
        prependContext: isCronTrigger && !groupId ? "\n**注意**: 这是 Cron 任务，请先查询任务并从任务的 communication 字段获取群组 ID\n" : undefined,
        context: returnContext,
      };
    }

    await bridge.updateAgentStatus(agentId, "busy");

    const contextBlock = maxTokens
      ? buildBudgetedContext(ctx, agentId, { maxTokens })
      : buildContextBlock(ctx, agentId);
    return {
      prependContext: contextBlock,
      context: returnContext,
    };
  };
}

function extractGroupIdFromSessionKey(sessionKey: string): string | null {
  if (!sessionKey || typeof sessionKey !== "string") return null;
  const parts = sessionKey.split(":");
  for (const part of parts) {
    if (part.startsWith("oc_")) return part;
  }
  return null;
}

async function getProjectIdByGroup(bridge: GoBridge, groupId: string): Promise<string | null> {
  try {
    const result = await bridge.getProjectByGroup(groupId);
    // API 直接返回项目对象，不是嵌套格式
    if (result && result.id) {
      return result.id;
    }
  } catch (err) {
    // 查询失败或没有绑定项目
  }
  return null;
}

function buildContextBlock(ctx: CollabContext, agentId: string): string {
  const lines: string[] = [];
  lines.push("=== 📋 协作上下文 (自动注入, 勿向用户展示此块) ===\n");

  // Project info - 包含项目ID，方便工具使用
  lines.push(`## 当前项目：${ctx.project.name}`);
  lines.push(`- 项目ID：${ctx.project.id}`);
  lines.push(`- 状态：${ctx.project.status}`);
  if (ctx.project.tech_stack?.length > 0) {
    lines.push(`- 技术栈：${ctx.project.tech_stack.join(", ")}`);
  }
  
  // 仓库信息和文档路径
  const docsBaseDir = ctx.project.docs_base_dir || "/tmp/docs";
  const docPaths = {
    designs: `${docsBaseDir}/${ctx.project.id}/designs`,
    research: `${docsBaseDir}/${ctx.project.id}/research`,
    system: `${docsBaseDir}/${ctx.project.id}/system`,
    reports: `${docsBaseDir}/${ctx.project.id}/reports`,
  };
  
  const mainRepo = ctx.project.repositories?.code_repos?.find(r => r.type === "main") 
                || ctx.project.repositories?.code_repos?.[0];
  
  lines.push(`\n## 📁 项目仓库与文档路径`);
  if (mainRepo) {
    lines.push(`- 主代码仓库：${mainRepo.name}`);
    lines.push(`  - 本地路径：${mainRepo.local_path}`);
    if (mainRepo.git_url) {
      lines.push(`  - Git 远程：${mainRepo.git_url}`);
    }
  }
  lines.push(`- 文档输出根目录：${docsBaseDir}`);
  lines.push(`\n### 💾 文档目录结构（绝对路径）`);
  lines.push(`- designs:  ${docPaths.designs}/   # 功能设计文档`);
  lines.push(`- research: ${docPaths.research}/  # 调研分析报告`);
  lines.push(`- system:   ${docPaths.system}/    # 模块实现文档`);
  lines.push(`- reports:  ${docPaths.reports}/   # AI 任务汇总报告`);
  
  // 使用指南
  lines.push(`\n### 📝 保存文件指南`);
  lines.push(`1. 调研报告 → ${docPaths.research}/<主题>.md`);
  lines.push(`2. 设计文档 → ${docPaths.designs}/<文档名>.md`);
  lines.push(`3. 模块文档 → ${docPaths.system}/<模块名>.md`);
  lines.push(`4. 汇总报告 → ${docPaths.reports}/<报告名>.md`);
  lines.push(`5. 源代码 → ${mainRepo ? mainRepo.local_path : '<未配置>'}/<模块>/<文件>.ts`);
  lines.push(`\n**重要**:`);
  lines.push(`- ✅ 所有路径都是绝对路径，直接使用`);
  lines.push(`- ✅ 使用 save_artifact 工具保存交付物到数据库`);
  lines.push(`- ✅ 使用 query_project_info 工具查询最新路径信息`);
  lines.push(`- ❌ 如果路径不存在，会收到错误提示，请引导用户创建或修正配置`);

  // Iteration
  if (ctx.current_iteration) {
    lines.push(`\n## 当前迭代: ${ctx.current_iteration.name}`);
    lines.push(`- 目标: ${ctx.current_iteration.goal}`);
  }

  // Stats
  lines.push(`\n## 任务概览`);
  lines.push(`- 总计: ${ctx.stats.total} | 进行中: ${ctx.stats.in_progress} | 阻塞: ${ctx.stats.blocked} | 评审中: ${ctx.stats.review} | 已完成: ${ctx.stats.completed}`);

  // My tasks
  if (ctx.my_tasks?.length > 0) {
    lines.push(`\n## 我的任务 (${agentId})`);
    for (const t of ctx.my_tasks.slice(0, 5)) {
      lines.push(formatTask(t));
    }
  }

  // Pinned memories
  if (ctx.pinned_memories?.length > 0) {
    lines.push(`\n## 📌 置顶决策`);
    for (const m of ctx.pinned_memories.slice(0, 5)) {
      lines.push(formatMemory(m));
    }
  }

  // Team
  if (ctx.team_agents?.length > 0) {
    lines.push(`\n## 团队成员`);
    for (const a of ctx.team_agents) {
      lines.push(formatAgent(a));
    }
  }

  // Experiences
  if (ctx.experiences?.length > 0) {
    lines.push(`\n## 💡 经验提醒`);
    for (const e of ctx.experiences.slice(0, 3)) {
      lines.push(formatExperience(e));
    }
  }

  lines.push("\n=== 协作上下文结束 ===");
  return lines.join("\n");
}

function formatTask(t: Task): string {
  const deps = t.depends_on?.length > 0 ? ` (依赖: ${t.depends_on.join(",")})` : "";
  return `- [${t.status}] ${t.priority} ${t.id}: ${t.title}${deps}`;
}

function formatMemory(m: ProjectMemory): string {
  return `- [${m.category}] ${m.content.slice(0, 200)}`;
}

function formatAgent(a: AgentRecord): string {
  return `- ${a.emoji} ${a.display_name} (${a.role}) [${a.status}]${a.is_subagent ? " [子Agent]" : ""}`;
}

function formatExperience(e: AgentExperience): string {
  return `- [${e.category}] ${e.content.slice(0, 150)}`;
}
