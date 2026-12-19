import { Readable } from "node:stream";
import { pathToFileURL } from "node:url";

const [binary, sdk, model, mode = "api", strictMcpArg = "1"] = process.argv.slice(1);
const { query } = await import(pathToFileURL(sdk).href);
const strictMcp = strictMcpArg !== "0";

async function probeSession(options, inspect) {
  const prompts = new Readable({ objectMode: true, read() {} });
  const session = query({ prompt: prompts, options });
  try {
    const init = await session.initializationResult();
    return inspect ? await inspect(session, init) : true;
  } catch {
    return null;
  } finally {
    prompts.push(null);
    session.close();
  }
}

async function readUsage(session) {
  const fn = session?.usage_EXPERIMENTAL_MAY_CHANGE_DO_NOT_RELY_ON_THIS_API_YET;
  if (typeof fn !== "function") return null;
  try {
    const res = await fn.call(session, { skipBehaviors: true });
    if (res && typeof res === "object") {
      return {
        rate_limits_available: Boolean(res.rate_limits_available),
        rate_limits: res.rate_limits ?? null,
      };
    }
  } catch {
    // Optional usage control request failed; caller treats usage as unavailable.
  }
  return null;
}

if (mode === "usageOnly" || mode === "modelsOnly") {
  const result = await probeSession({
    pathToClaudeCodeExecutable: binary,
    persistSession: false,
    settingSources: [],
    allowedTools: [],
    mcpServers: {},
    ...(strictMcp ? { strictMcpConfig: true } : {}),
    settings: { disableAllHooks: true },
    extraArgs: { "no-chrome": null },
  }, async (session, init) => {
    if (mode === "modelsOnly") {
      const models = await session.supportedModels();
      return Array.isArray(models) ? { probed: true, account: init?.account ?? null, models } : null;
    }
    const usage = await readUsage(session);
    return {
      probed: true,
      account: init?.account ?? null,
      usage,
    };
  });
  if (result) {
    process.stdout.write(JSON.stringify(result));
  } else {
    process.exitCode = 1;
  }
  process.exit();
}

const permissions = {
  readOnly: false,
  default: false,
  autoApprove: false,
  acceptEdits: false,
  yolo: false,
  bypassPermissions: false,
  bypassRestricted: false,
};
let models = [];
let account = null;
let usage = null;

const baseOptions = {
  pathToClaudeCodeExecutable: binary,
  ...(model ? { model } : {}),
  persistSession: false,
  settingSources: [],
  tools: ["Read", "Glob", "Grep"],
  permissionMode: "default",
  permissionPrompts: "host",
  mcpServers: {},
  ...(strictMcp ? { strictMcpConfig: true } : {}),
  settings: {
    disableAllHooks: true,
    sandbox: {
      enabled: true,
      failIfUnavailable: true,
      allowUnsandboxedCommands: false,
      autoAllowBashIfSandboxed: false,
      filesystem: { allowWrite: [] },
    },
    permissions: { deny: ["Edit", "Write", "Bash"] },
  },
  extraArgs: { restricted: null, "no-chrome": null },
};

const base = await probeSession(baseOptions, async (session, init) => {
  permissions.default = true;
  permissions.readOnly = true;
  permissions.autoApprove = true;
  if (init?.account && typeof init.account === "object") {
    account = init.account;
  }
  try {
    const list = await session.supportedModels();
    if (Array.isArray(list) && list.length > 0) {
      models = list;
    } else if (Array.isArray(init?.models) && init.models.length > 0) {
      models = init.models;
    }
  } catch {
    if (Array.isArray(init?.models) && init.models.length > 0) {
      models = init.models;
    }
  }
  if (mode === "account") {
    usage = await readUsage(session);
  }
  if (typeof session.setPermissionMode === "function") {
    try {
      await session.setPermissionMode("acceptEdits");
      await session.setPermissionMode("default");
      permissions.acceptEdits = true;
    } catch {
      // Auto-approve still enforces host approval inside the sandbox.
    }
  }
  return true;
});

if (base) {
  const yoloBase = {
    pathToClaudeCodeExecutable: binary,
    persistSession: false,
    settingSources: [],
    tools: [],
    permissionMode: "bypassPermissions",
    allowDangerouslySkipPermissions: true,
    permissionPrompts: "host",
    mcpServers: {},
    ...(strictMcp ? { strictMcpConfig: true } : {}),
    settings: { disableAllHooks: true, sandbox: { enabled: false, allowUnsandboxedCommands: true } },
  };
  if (await probeSession({ ...yoloBase, extraArgs: { restricted: null, "no-chrome": null } })) {
    permissions.yolo = true;
    permissions.bypassPermissions = true;
    permissions.bypassRestricted = true;
  } else if (await probeSession({ ...yoloBase, extraArgs: { "no-chrome": null } })) {
    permissions.yolo = true;
    permissions.bypassPermissions = true;
    permissions.bypassRestricted = false;
  }
  process.stdout.write(JSON.stringify({ probed: true, account, models, permissions, usage }));
} else {
  process.exitCode = 1;
}
