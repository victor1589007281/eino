// OpenClaw Plugin SDK types (peer dependency)
// These mirror the OpenClaw plugin-sdk interfaces for type safety

export interface PluginApi {
  registerTool(
    factory: (() => ToolDefinition | ToolDefinition[]) | ToolDefinition,
    opts: { names: string[] }
  ): void;
  on(hookName: string, handler: (...args: any[]) => any, opts?: { priority?: number }): void;
  registerCommand(cmd: CommandDefinition): void;
  registerService(svc: ServiceDefinition): void;
  registerHttpRoute(route: HttpRouteDefinition): void;
  getConfig(): PluginConfig;
}

export interface ToolDefinition {
  name?: string;
  description: string;
  parameters: Record<string, any>;
  execute(params: Record<string, any>, context: ToolContext): Promise<string>;
}

export interface ToolContext {
  agentId: string;
  sessionKey: string;
  projectId?: string;
  channelId?: string;  // 飞书群聊 ID (oc_开头)
  prompt?: string;     // 当前 prompt 内容
}

export interface CommandDefinition {
  name: string;
  description: string;
  handler(args: string[], context: CommandContext): Promise<string>;
}

export interface CommandContext {
  agentId: string;
  channelId: string;
}

export interface ServiceDefinition {
  id: string;
  start(ctx: ServiceContext): Promise<void> | void;
  stop?(): Promise<void> | void;
}

export interface ServiceContext {
  logger: Logger;
}

export interface HttpRouteDefinition {
  method: "GET" | "POST" | "PATCH" | "DELETE";
  path: string;
  handler(req: any, res: any): Promise<void>;
}

export interface PluginConfig {
  goServiceUrl: string;
  feishuEnabled: boolean;
  contextMaxTokens: number;
  heartbeatIntervalMs: number;
}

export interface Logger {
  info(msg: string, ...args: any[]): void;
  warn(msg: string, ...args: any[]): void;
  error(msg: string, ...args: any[]): void;
}

// Hook event types
export interface BeforeAgentStartEvent {
  agentId: string;
  sessionKey: string;
  messages: Message[];
}

export interface BeforeAgentStartResult {
  prependContext?: string;
  systemPrompt?: string;
  context?: {
    projectId?: string;
    channelId?: string;
  };
}

export interface MessageSendingEvent {
  agentId: string;
  sessionKey: string;
  content: string;
  channelId?: string;
}

export interface MessageSendingResult {
  content?: string;
  cancel?: boolean;
}

export interface BeforeToolCallEvent {
  agentId: string;
  sessionKey: string;
  toolName: string;
  params: Record<string, any>;
}

export interface BeforeToolCallResult {
  params?: Record<string, any>;
  block?: boolean;
  blockReason?: string;
}

export interface AfterToolCallEvent {
  agentId: string;
  sessionKey: string;
  toolName: string;
  params: Record<string, any>;
  result: string;
  error?: string;
}

export interface AgentEndEvent {
  agentId: string;
  sessionKey: string;
  error?: string;
  tokenUsage?: { input: number; output: number };
}

export interface BeforeCompactionEvent {
  agentId: string;
  sessionKey: string;
  messageCount: number;
  totalTokens: number;
}

export interface Message {
  role: string;
  content: string;
}

// Go service API types
export interface CollabContext {
  project: Project;
  current_iteration?: Iteration;
  pinned_memories: ProjectMemory[];
  my_tasks: Task[];
  team_agents: AgentRecord[];
  stats: TaskStats;
  experiences: AgentExperience[];
}

export interface Project {
  id: string;
  name: string;
  description: string;
  group_id: string;
  status: string;
  team_agents: string[];
  tech_stack: string[];
  // 仓库配置（JSON）
  repositories?: RepositoryConfig;
  // 文档输出根目录（绝对路径）
  docs_base_dir?: string;
}

// 仓库配置
export interface RepositoryConfig {
  code_repos?: CodeRepository[];        // 代码仓库列表
  doc_repos?: DocRepository[];          // 文档仓库（可选）
  reference_repos?: ReferenceRepository[]; // 参考源码仓库
}

// 代码仓库
export interface CodeRepository {
  name: string;       // 仓库名称
  type: string;       // main | reference
  git_url: string;    // Git 远程地址
  local_path: string; // 本地绝对路径
  branch?: string;    // 默认分支
}

// 文档仓库
export interface DocRepository {
  name: string;
  git_url: string;
  local_path: string;
  branch?: string;
}

// 参考源码仓库
export interface ReferenceRepository {
  name: string;
  git_url: string;
  local_path: string;
  purpose?: string;   // 用途说明
}

export interface Iteration {
  id: string;
  project_id: string;
  name: string;
  goal: string;
  status: string;
}

export interface ProjectMemory {
  id: string;
  project_id: string;
  category: string;
  content: string;
  pinned: boolean;
}

export interface TaskCommunication {
  channel_type: string;  // feishu / telegram / discord / etc.
  channel_id: string;    // 群聊ID (如: oc_xxx)
  bot_app_id: string;    // 机器人ID
  thread_id?: string;    // 话题ID (可选)
  message_id?: string;   // 原始消息ID
}

export interface Task {
  id: string;
  project_id: string;
  parent_id?: string;
  title: string;
  description: string;
  assignee: string;
  assigned_by?: string;
  status: string;
  priority: string;
  deliverable: string;
  acceptance: string;
  result?: string;
  depends_on: string[];
  artifacts: string[];
  topology: string;
  communication?: TaskCommunication;  // 通信渠道信息
}

export interface TaskStats {
  total: number;
  in_progress: number;
  blocked: number;
  completed: number;
  review: number;
}

export interface AgentRecord {
  id: string;
  display_name: string;
  emoji: string;
  role: string;
  skills: string[];
  status: string;
  is_subagent: boolean;
  parent_agent: string;
  current_load: number;
}

export interface AgentExperience {
  id: string;
  agent_id: string;
  category: string;
  content: string;
  tags: string[];
}
