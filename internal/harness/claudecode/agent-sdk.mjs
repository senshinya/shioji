import { randomUUID } from "node:crypto";
import { once } from "node:events";
import { createInterface } from "node:readline";
import { Readable } from "node:stream";
import { pathToFileURL } from "node:url";

const { query } = await import(pathToFileURL(process.argv.at(-1)).href);
const goalService = "shioji_goal";
const goalTool = "mcp__shioji_goal__report_goal";
const historyService = "shioji_history";
const historyTools = new Set([
  "mcp__shioji_history__shioji_history_list",
  "mcp__shioji_history__shioji_history_search",
  "mcp__shioji_history__shioji_history_read",
]);
const orchService = "shioji_orch";
const orchTools = new Set([
  "mcp__shioji_orch__orch_devices",
  "mcp__shioji_orch__orch_runtimes",
  "mcp__shioji_orch__orch_delegate",
  "mcp__shioji_orch__orch_send",
  "mcp__shioji_orch__orch_inspect",
  "mcp__shioji_orch__orch_stop",
  "mcp__shioji_orch__orch_report",
]);

async function emit(message) {
  if (!process.stdout.write(JSON.stringify(message) + "\n")) {
    await once(process.stdout, "drain");
  }
}

async function run() {
  const lines = createInterface({ input: process.stdin, crlfDelay: Infinity });
  const commands = lines[Symbol.asyncIterator]();
  const first = await commands.next();
  if (first.done) return;
  const start = JSON.parse(first.value);
  if (start.type !== "start") throw new Error("Expected a session start");

  let closed = false;
  let active;
  const approvals = new Map();
  const close = () => {
    if (closed) return;
    closed = true;
    for (const resolve of approvals.values()) resolve(null);
    active?.close();
    lines.close();
  };
  lines.once("close", close);

  const defaultTools = ["Read", "Glob", "Grep", "Edit", "Write", "Bash", "AskUserQuestion", "ExitPlanMode", "Agent", "TodoWrite", "TaskCreate", "TaskUpdate", "TaskList", "TaskGet"];
  const readOnlyTools = ["Read", "Glob", "Grep", "Bash", "AskUserQuestion", "ExitPlanMode", "Agent", "TodoWrite", "TaskCreate", "TaskUpdate", "TaskList", "TaskGet"];
  const permissionModeFor = (config) => {
    if (config?.plan) return "plan";
    if (config?.permission === "yolo") return "bypassPermissions";
    if (config?.permission === "auto-approve" && start.accept_edits) return "acceptEdits";
    return "default";
  };
  const extraArgsFor = (config) => {
    const args = { "no-chrome": null, "replay-user-messages": null };
    if (config?.permission !== "read-only" && (config?.permission !== "yolo" || start.bypass_restricted)) {
      args.restricted = null;
    }
    return args;
  };

  function open(thread, resume, config, mcp, revision) {
    const prompts = new Readable({ objectMode: true, read() {} });
    const connection = { thread, config, liveModel: config?.model || start.model, prompts, mcp, revision, skillCommands: new Set(),
      inputIDs: new Set(), pendingSteers: new Set(), workTasks: new Map(), workRunIDs: new Map(),
      foregroundTasks: new Map(), pendingWork: false, running: false, interrupting: false,
      observingContext: false, heldGoalKey: undefined, heldWorkContinuation: false, heldResultUUID: undefined };
    const session = query({
      prompt: prompts,
      options: {
        pathToClaudeCodeExecutable: start.binary,
        promptSuggestions: !start.title,
        ...(start.title
          ? { persistSession: false, maxTurns: 1 }
          : resume ? { resume: thread } : { sessionId: thread }),
        ...(!start.title ? { systemPrompt: { type: "preset", preset: "claude_code", ...(start.uiGuide ? { append: start.uiGuide } : {}) } } : {}),
        model: config?.model || start.model,
        additionalDirectories: start.directories ?? [],
        settings: { ...start.settings, ...(config.effort ? { effortLevel: config.effort } : {}),
          ...(config.fast ? { fastMode: true } : {}) },
        settingSources: start.title ? [] : (start.setting_sources ?? ["user", "project", "local"]),
        tools: start.title ? [] : (config.permission === "read-only" ? readOnlyTools : defaultTools),
        permissionMode: permissionModeFor(config),
        ...(config.permission === "yolo" ? { allowDangerouslySkipPermissions: true } : {}),
        permissionPrompts: "host",
        includePartialMessages: true,
        ...(start.strict_mcp_config !== false ? { strictMcpConfig: true } : {}),
        mcpServers: mcp ?? {},
        extraArgs: extraArgsFor(config),
        async canUseTool(name, input, { signal, toolUseID, agentID, decisionReason, blockedPath, suggestions }) {
          if (start.title || connection !== active || signal.aborted) {
            return { behavior: "deny", message: "Tool request cancelled." };
          }
          if (name === goalTool && connection.goalKey && input.key === connection.goalKey) {
            return { behavior: "allow", updatedInput: input };
          }
          if (historyTools.has(name) || orchTools.has(name)) {
            return { behavior: "allow", updatedInput: input };
          }
          const id = randomUUID();
          const decision = new Promise((resolve) => approvals.set(id, resolve));
          const cancel = () => {
            approvals.get(id)?.(null);
            if (!closed && connection === active) {
              void emit({ type: "approval_cancelled", session_id: thread, request_id: id }).catch(close);
            }
          };
          signal.addEventListener("abort", cancel, { once: true });
          try {
            await emit({
              type: "approval",
              session_id: thread,
              request_id: id,
              tool_name: name,
              tool_use_id: toolUseID,
              agent_id: agentID,
              input,
              ...(decisionReason ? { decision_reason: decisionReason } : {}),
              ...(blockedPath ? { blocked_path: blockedPath } : {}),
              ...(Array.isArray(suggestions) && suggestions.length ? { suggestions } : {}),
            });
            const reply = await decision;
            if (!reply || signal.aborted || closed || connection !== active) {
              return { behavior: "deny", message: "Tool request cancelled." };
            }
            void emit({ type: "approval_applied", session_id: thread, request_id: id }).catch(close);
            if (!reply.allow) return {
              behavior: "deny",
              message: reply.feedback || (name === "ExitPlanMode"
                ? "The client captured the proposed plan. Stop here and wait for the user's next turn."
                : "Tool request declined."),
            };
            const updatedInput = name === "AskUserQuestion"
              ? { questions: input.questions, answers: reply.answers }
              : input;
            return {
              behavior: "allow",
              updatedInput,
              ...(Array.isArray(reply.updated_permissions) && reply.updated_permissions.length
                ? { updatedPermissions: reply.updated_permissions }
                : {}),
            };
          } finally {
            approvals.delete(id);
            signal.removeEventListener("abort", cancel);
          }
        },
      },
    });
    connection.session = session;
    connection.close = () => {
      prompts.push(null);
      session.close();
    };
    return connection;
  }

  async function applyTools(connection, message) {
    const needsGoal = Boolean(message.goal_key);
    if (message.mcp_revision === connection.revision && needsGoal === Boolean(connection.goalServer)) return true;
    const mcp = message.mcp ?? connection.mcp ?? {};
    const servers = { ...mcp };
    if (needsGoal) {
      connection.goalServer = message.goal_server;
      if (!connection.goalServer) return false;
      servers[goalService] = connection.goalServer;
    }
    try {
      if (needsGoal || connection.goalServer || Object.keys(mcp).length || Object.keys(connection.mcp ?? {}).length) {
        const result = await connection.session.setMcpServers(servers);
        if (needsGoal && result?.errors?.[goalService]) return false;
      }
    } catch (error) {
      if (needsGoal) return false;
      throw error;
    }
    if (!needsGoal) connection.goalServer = undefined;
    connection.mcp = mcp;
    connection.revision = message.mcp_revision;
    void observeMcp(connection).catch(close);
    return true;
  }

  async function loadSkill(connection, message) {
    if (!message.skill_command || connection.skillCommands.has(message.skill_command)) return true;
    try {
      const result = await connection.session.reloadPlugins({ addPlugins: message.skill_plugins });
      if (!result.commands?.some(({ name }) => name === message.skill_command)) return false;
      connection.skillCommands.add(message.skill_command);
      return true;
    } catch {
      return false;
    }
  }

  function observeMcp(connection) {
    const revision = connection.revision;
    if (!revision || closed || active !== connection) return Promise.resolve();
    if (!Object.keys(connection.mcp ?? {}).length) {
      return emit({ type: "mcp_status", session_id: connection.thread, mcp_revision: revision, servers: [] });
    }
    return connection.session.mcpServerStatus().then((servers) => {
      if (closed || active !== connection || connection.revision !== revision) return;
      return emit({ type: "mcp_status", session_id: connection.thread, mcp_revision: revision, servers: servers.filter(({ name }) => name !== goalService && name !== historyService && name !== orchService).map(({ name, status, tools }) => ({
        name, status, tools: tools?.map(({ name, description }) => ({ name, description })),
      })) });
    }).catch(() => {});
  }

  function observeContextUsage(connection, uuid) {
    if (start.title || !uuid || connection.observingContext || closed || active !== connection) return;
    connection.observingContext = true;
    const { session, thread } = connection;
    // Summary is local. A slow observation must never hold a turn open.
    void session.getContextUsage({ detail: "summary" }).then((usage) => {
      if (closed || active !== connection) return;
      return emit({
        type: "context_usage",
        session_id: thread,
        uuid,
        used_tokens: Number.isSafeInteger(usage.totalTokens) ? usage.totalTokens : undefined,
        limit_tokens: Number.isSafeInteger(usage.rawMaxTokens) ? usage.rawMaxTokens : undefined,
      });
    }).catch(() => {
      // Gateways or older CLIs may not provide context counts.
    }).finally(() => {
      connection.observingContext = false;
    });
  }

  function modelMatches(current, reported) {
    const normalize = (id) => id?.trim().toLowerCase().replace(/\[1m\]$/, "");
    const expected = normalize(current);
    const original = normalize(reported);
    return expected === original ||
      (["opus", "sonnet", "haiku"].includes(expected) && original?.startsWith(`claude-${expected}-`));
  }

  async function stream(connection) {
    const { session } = connection;
    try {
      for await (const message of session) {
        if (closed || active !== connection) return;
        if (message.type === "system" && (message.subtype === "model_refusal_fallback" || message.subtype === "informational")) {
          if (!hasActiveTurn(connection) || message.isReplay || message.session_id !== connection.thread ||
              !ownsResult(connection, message) || (message.refused_user_message_uuid &&
              !connection.inputIDs.has(message.refused_user_message_uuid))) continue;
          if (message.subtype === "model_refusal_fallback" && message.scope !== "local") {
            if ((message.scope && message.scope !== "session") || isChildWorkFrame(message) || message.agent_id ||
                message.direction === "revert" || !message.original_model || !message.fallback_model ||
                !modelMatches(connection.liveModel, message.original_model)) continue;
            // A CLI refusal may swap the session model without changing our selected configuration.
            connection.liveModel = message.fallback_model;
          }
        }
        observeWorkTasks(connection, message);
        observeWorkContinuation(connection, message);
        const settledResultUUID = observeSteers(connection, message);
        const ownedResult = message.type === "result" && ownsResult(connection, message);
        if (ownedResult) {
          const interrupted = Boolean(connection.interruption || connection.interrupting) ||
            message.terminal_reason === "aborted_tools" || message.terminal_reason === "aborted_streaming";
          const awaitingSteer = connection.pendingSteers.size > 0 && !interrupted;
          connection.heldGoalKey = awaitingSteer ? connection.goalKey : undefined;
          connection.heldWorkContinuation = awaitingSteer && Boolean(connection.workContinuation);
          connection.heldResultUUID = awaitingSteer && !message.is_error && message.uuid ? message.uuid : undefined;
          connection.goalKey = undefined;
          connection.acceptsSteers = false;
          connection.running = false;
          connection.workContinuation = false;
          if (interrupted) connection.pendingWork = false;
          if (connection.interruption) await connection.interruption;
          if (!awaitingSteer) connection.interrupting = false;
        }
        await emit(message);
        if (ownedResult && connection.pendingSteers.size === 0 && !message.is_error && message.uuid) {
          observeContextUsage(connection, message.uuid);
        } else if (settledResultUUID) {
          observeContextUsage(connection, settledResultUUID);
        }
      }
    } catch {
      if (!closed && active === connection) process.exitCode = 1;
    } finally {
      if (active === connection) close();
    }
  }

  function isEmptyTaskNotificationResult(message) {
    return (
      message.type === "result" &&
      message.origin?.kind === "task-notification" &&
      message.subtype === "success" &&
      !message.is_error &&
      message.num_turns === 0 &&
      !message.result &&
      (!message.terminal_reason || message.terminal_reason === "completed")
    );
  }

  function isChildWorkFrame(message) {
    return Boolean(
      message.parent_tool_use_id ||
      (message.agent_id && (message.type === "user" || message.type === "assistant" || message.type === "stream_event"))
    );
  }

  function hasToolResultBlock(message) {
    const content = message.message?.content;
    return Array.isArray(content) && content.some((block) => block?.type === "tool_result");
  }

  function isWorkContinuationStart(message) {
    if (message.user_message_uuid || message.user_message_uuids?.length) return false;
    if (message.origin?.kind && message.origin.kind !== "task-notification") return false;
    if (message.type === "stream_event" || message.type === "assistant") return true;
    if (message.type === "system") {
      return message.subtype === "compact_boundary" ||
        (message.subtype === "status" && (message.status === "requesting" || message.status === "compacting"));
    }
    return false;
  }

  function hasActiveTurn(connection) {
    return connection.running || connection.pendingSteers.size > 0;
  }

  function observeWorkTasks(connection, message) {
    if (start.title) return;
    if (message.type === "system" && message.task_id) {
      const taskID = message.task_id;
      const exists = connection.workTasks.has(taskID);
      const runID = connection.workRunIDs.get(taskID) || "";
      const incomingRunID = message.run_id || "";
      if (message.subtype === "task_started") {
        if (!hasActiveTurn(connection) || message.owned_by_subagent ||
            (runID && incomingRunID <= runID) || (exists && !incomingRunID)) {
          return;
        }
        if (!message.is_backgrounded && message.task_type !== "local_agent") {
          connection.foregroundTasks.set(taskID, incomingRunID);
          return;
        }
        connection.foregroundTasks.delete(taskID);
        if (incomingRunID) connection.workRunIDs.set(taskID, incomingRunID);
        connection.workTasks.set(taskID, true);
        return;
      }
      if (message.subtype === "task_updated") {
        if (exists || !message.patch || !connection.foregroundTasks.has(taskID)) return;
        if (message.patch.is_backgrounded === true) {
          const fgRunID = connection.foregroundTasks.get(taskID) || "";
          if (fgRunID && incomingRunID && incomingRunID !== fgRunID) return;
          const effectiveRunID = incomingRunID || fgRunID;
          if (runID && effectiveRunID && effectiveRunID <= runID) return;
          connection.foregroundTasks.delete(taskID);
          if (effectiveRunID) connection.workRunIDs.set(taskID, effectiveRunID);
          connection.workTasks.set(taskID, true);
        } else if (["completed", "failed", "killed"].includes(message.patch.status)) {
          connection.foregroundTasks.delete(taskID);
        }
        return;
      }
      if (message.subtype === "task_notification") {
        if (!exists || incomingRunID !== runID) {
          if (!exists) connection.foregroundTasks.delete(taskID);
          return;
        }
        if (!["completed", "failed", "stopped", "cancelled", "interrupted"].includes(message.status)) return;
        connection.workTasks.delete(taskID);
        connection.pendingWork = true;
      }
      return;
    }
    if (hasActiveTurn(connection) && !isChildWorkFrame(message) && message.type === "user" && !message.isReplay && hasToolResultBlock(message)) {
      if (!message.origin?.kind || message.origin.kind === "human") {
        const ids = message.user_message_uuids?.length ? message.user_message_uuids : [message.user_message_uuid].filter(Boolean);
        if (!ids.length || ids.some((id) => connection.inputIDs.has(id))) {
          connection.pendingWork = false;
        }
      }
    }
  }

  function observeWorkContinuation(connection, message) {
    if (start.title || connection.running || connection.pendingSteers.size > 0) return;
    if (message.type === "system" && message.task_id) return;
    if (isChildWorkFrame(message)) return;
    if (isEmptyTaskNotificationResult(message)) return;
    let trigger = false;
    if (message.origin?.kind === "task-notification") {
      trigger = message.type === "user" || message.type === "result" || isWorkContinuationStart(message);
    } else if (connection.pendingWork && isWorkContinuationStart(message)) {
      trigger = true;
    }
    if (!trigger) return;
    connection.turn = message.uuid || "";
    connection.inputIDs = new Set(message.uuid ? [message.uuid] : []);
    connection.pendingSteers.clear();
    connection.pendingWork = false;
    connection.running = true;
    connection.workContinuation = true;
    connection.acceptsSteers = true;
    connection.interrupting = false;
    connection.heldGoalKey = undefined;
    connection.heldWorkContinuation = false;
    connection.heldResultUUID = undefined;
  }

  function ownsResult(connection, message) {
    if (isEmptyTaskNotificationResult(message)) {
      return false;
    }
    const ids = message.user_message_uuids?.length ? message.user_message_uuids : [message.user_message_uuid].filter(Boolean);
    if (ids.some((id) => connection.inputIDs.has(id))) {
      return true;
    }
    if (message.origin?.kind === "task-notification") {
      return Boolean(connection.workContinuation);
    }
    if (ids.length) return false;
    return !message.origin?.kind || message.origin.kind === "human";
  }

  function activateSteer(connection) {
    connection.running = true;
    connection.heldResultUUID = undefined;
    if (!connection.interrupting) {
      connection.acceptsSteers = true;
    }
    if (connection.heldGoalKey) {
      connection.goalKey = connection.heldGoalKey;
      connection.heldGoalKey = undefined;
    }
    if (connection.heldWorkContinuation) {
      connection.workContinuation = true;
      connection.heldWorkContinuation = false;
    }
  }

  function clearHeldTurnState(connection) {
    if (connection.pendingSteers.size === 0 && !connection.running) {
      connection.heldGoalKey = undefined;
      connection.heldWorkContinuation = false;
      connection.interrupting = false;
      const uuid = connection.heldResultUUID;
      connection.heldResultUUID = undefined;
      return uuid;
    }
    return undefined;
  }

  function steerRefusalReason(connection, message) {
    if (connection.thread !== message.thread) return "thread_changed";
    if (connection.turn !== message.turn) return "turn_changed";
    if (!connection.acceptsSteers) {
      if (connection.interrupting) return "interrupted";
      if (connection.pendingSteers.size > 0) return "turn_settling";
      return "turn_ended";
    }
    return "";
  }

  function observeSteers(connection, message) {
    if (message.type === "user" && message.origin?.kind === "task-notification") return undefined;
    if (message.type === "command_lifecycle") {
      if (["started", "cancelled", "discarded", "refused"].includes(message.state) &&
          connection.pendingSteers.delete(message.command_uuid)) {
        if (message.state === "started") {
          activateSteer(connection);
        } else {
          connection.inputIDs.delete(message.command_uuid);
          return clearHeldTurnState(connection);
        }
      }
      return undefined;
    }
    const echoed = message.type === "user"
      ? (message.isReplay ? [message.uuid] : [])
      : [message.user_message_uuid, ...(message.user_message_uuids ?? [])];
    for (const id of echoed) {
      if (id && connection.pendingSteers.delete(id)) {
        activateSteer(connection);
      }
    }
  }

  try {
    active = open(start.thread, start.resume, start.configuration ?? {}, start.mcp, start.mcp_revision);
    const initialized = await active.session.initializationResult();
    if (closed) return;
    await emit({
      type: "ready",
      ready_commands: initialized?.commands?.map(({ name }) => name) ?? [],
    });
    void stream(active);
    void observeMcp(active).catch(close);

    for await (const line of commands) {
      if (closed) return;
      const message = JSON.parse(line);
      switch (message.type) {
        case "prompt":
          if (message.thread && active.thread !== message.thread) throw new Error("Prompt belongs to a different session");
          if (!await loadSkill(active, message)) {
            await emit({ type: "input_refused", session_id: active.thread, uuid: message.uuid, reason: "skill_not_loaded" });
            break;
          }
          if (!await applyTools(active, message)) {
            await emit({ type: "input_refused", session_id: active.thread, uuid: message.uuid, reason: "goal_tool_unavailable" });
            break;
          }
          const config = message.configuration ?? active.config;
          // Keep using the same SDK query across turns. Reset the temporary
          // override to the user's own setting when predictions are re-enabled.
          const suppress = Boolean(message.disable_suggestions);
          if (suppress !== Boolean(active.suppressSuggestions) && !start.title) {
            try {
              await active.session.applyFlagSettings({ promptSuggestionEnabled: suppress ? false : null });
              active.suppressSuggestions = suppress;
            } catch {
              // Older SDKs may not support live flag changes. The adapter also gates delivery.
            }
          }
          const requestedModel = config.model || start.model;
          if (requestedModel && requestedModel !== active.liveModel) {
            try {
              await active.session.setModel(requestedModel);
              active.liveModel = requestedModel;
            } catch {
              await emit({ type: "input_refused", session_id: active.thread, uuid: message.uuid, reason: "model_restore_failed" });
              break;
            }
          }
          if (permissionModeFor(config) !== permissionModeFor(active.config)) {
            await active.session.setPermissionMode(permissionModeFor(config));
          }
          if (config.effort !== active.config.effort || config.fast !== active.config.fast) {
            await active.session.applyFlagSettings({ effortLevel: config.effort || null, fastMode: config.fast || null });
          }
          active.config = config;
          active.turn = message.uuid;
          active.inputIDs = new Set([message.uuid]);
          active.pendingSteers.clear();
          active.foregroundTasks.clear();
          active.pendingWork = false;
          active.running = true;
          active.workContinuation = false;
          active.goalKey = message.goal_key;
          active.acceptsSteers = true;
          active.interrupting = false;
          active.heldGoalKey = undefined;
          active.heldWorkContinuation = false;
          active.heldResultUUID = undefined;
          active.prompts.push({
            type: "user",
            uuid: message.uuid,
            session_id: active.thread,
            parent_tool_use_id: null,
            message: { role: "user", content: message.content },
          });
          break;
        case "steer": {
          let reason = steerRefusalReason(active, message);
          if (!reason && !await loadSkill(active, message)) {
            reason = "skill_not_loaded";
          }
          if (!reason) {
            reason = steerRefusalReason(active, message);
          }
          if (reason) {
            await emit({
              type: "command_lifecycle",
              session_id: message.thread || active.thread,
              command_uuid: message.uuid,
              state: "refused",
              reason,
            });
            break;
          }
          active.inputIDs.add(message.uuid);
          active.pendingSteers.add(message.uuid);
          active.prompts.push({
            type: "user",
            uuid: message.uuid,
            session_id: active.thread,
            priority: "next",
            parent_tool_use_id: null,
            message: { role: "user", content: message.content },
          });
          break;
        }
        case "approval":
          approvals.get(message.request_id)?.(message);
          break;
        case "get_usage": {
          let usage = null;
          try {
            const fn = active?.session?.usage_EXPERIMENTAL_MAY_CHANGE_DO_NOT_RELY_ON_THIS_API_YET;
            if (typeof fn === "function") {
              const res = await fn.call(active.session, { skipBehaviors: true });
              if (res && typeof res === "object") {
                usage = {
                  rate_limits_available: Boolean(res.rate_limits_available),
                  rate_limits: res.rate_limits ?? null,
                };
              }
            }
          } catch {
            // Optional usage control request failed; return null.
          }
          if (!closed) await emit({ type: "usage_result", session_id: active.thread, request_id: message.request_id, quota_usage: usage });
          break;
        }
        case "stop_work": {
          let ok = false;
          try {
            if (message.thread === active.thread) {
              await active.session.stopTask(message.task_id);
              ok = true;
            }
          } catch {
            // The worker still observes the native task lifecycle.
          }
          if (!closed) await emit({ type: "work_stopped", session_id: active.thread, request_id: message.request_id, ok });
          break;
        }
        case "interrupt": {
          const connection = active;
          if (connection.thread !== message.thread || connection.turn !== message.uuid ||
              !hasActiveTurn(connection)) break;
          connection.acceptsSteers = false;
          connection.interrupting = true;
          connection.pendingWork = false;
          connection.heldGoalKey = undefined;
          connection.heldWorkContinuation = false;
          connection.heldResultUUID = undefined;
          connection.interruption = (async () => {
            const outcome = await connection.session.interrupt({ cancelQueued: true });
            if (outcome?.still_queued?.length) throw new Error("Interrupted session still holds queued input");
            await emit({ type: "interrupt_applied", session_id: connection.thread, uuid: message.uuid });
            for (const uuid of outcome?.cancelled ?? []) {
              connection.pendingSteers.delete(uuid);
              connection.inputIDs.delete(uuid);
              await emit({ type: "command_lifecycle", session_id: connection.thread, command_uuid: uuid, state: "cancelled", reason: "interrupted" });
            }
          })();
          try {
            await connection.interruption;
          } finally {
            connection.interruption = undefined;
            clearHeldTurnState(connection);
          }
          break;
        }
        case "activate_history": {
          const previous = active;
          active = open(message.thread, message.resume, previous.config, previous.mcp, previous.revision);
          previous.close();
          await active.session.initializationResult();
          if (closed) return;
          void stream(active);
          void observeMcp(active).catch(close);
          break;
        }
        default:
          throw new Error("Unexpected session command");
      }
    }
  } finally {
    close();
  }
}

await run().catch(() => {
  // Errors from the SDK can include provider configuration or prompt content.
  // Shioji reports initialization and runtime loss from the pipe lifecycle.
  process.exitCode = 1;
});
