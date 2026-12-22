import {pathToFileURL} from 'node:url'
import {resolve} from 'node:path'
import {Readable} from 'node:stream'
import {pipeline} from 'node:stream/promises'
import {createServer} from 'node:http'
import {AsyncLocalStorage} from 'node:async_hooks'

console.log = console.error

// Only these public fields enter the result frame. Never serialize an exception,
// headers, a failed response body or stderr. The worker filters the text again.
const requestSecrets = new AsyncLocalStorage()
function diagnostic(error, hint) {
  // JSON parse errors may quote sensitive input.
  if (error instanceof SyntaxError) return {}
  function field(text) {
    if (typeof text !== 'string' || text.length > 8192) return ''
    for (const secret of requestSecrets.getStore() ?? []) {
      if (typeof secret === 'string' && secret) text = text.replaceAll(secret, '[已隐藏]')
    }
    return text
  }
  return {
    message: field(typeof error === 'string' ? error : error?.message),
    hint: field(error?.hint ?? error?.suggestion ?? hint)
  }
}

async function responseError(res) {
  // A provider may return a proxy's HTML page or an unbounded stream.
  if (!res.body || /text\/(?:html|event-stream)/i.test(res.headers.get('content-type') ?? '')) return {}
  const chunks = []
  let size = 0
  try {
    for await (const chunk of res.body) {
      size += chunk.length
      if (size > 16384) return {}
      chunks.push(chunk)
    }
    const body = JSON.parse(Buffer.concat(chunks).toString())
    if (!body || typeof body !== 'object') return {}
    return diagnostic(body.error ?? body, body.hint)
  } catch {
    return {}
  }
}

function tokens(n) {
  return Number.isSafeInteger(n) && n > 0 ? n : undefined
}

function fastTier(m) {
  const tiers = Array.isArray(m.serviceTiers) ? m.serviceTiers.map(t => t?.id ?? t) : []
  if (m.fast === true || tiers.includes('priority')) return 'priority'
  if (tiers.includes('fast')) return 'fast'
}

function providerModel(m) {
  const caps = m.capabilities ?? {}
  const reasoning = caps.reasoning ?? m.reasoning
  const image = caps.input?.image ?? m.modalities?.input?.includes('image') ?? caps.attachment ?? m.attachment
  const tools = caps.toolcall ?? m.tool_call
  const input = tokens(m.limit?.input)
  const context = tokens(m.limit?.context)
  const model = {
    id: m.id, name: m.name || m.id,
    contextWindow: input && context ? Math.min(input, context) : input ?? context,
    maxInputTokens: input, maxOutputTokens: tokens(m.limit?.output),
    imageInput: typeof image === 'boolean' ? image : undefined,
    toolCalls: typeof tools === 'boolean' ? tools : undefined,
    fast:!!fastTier(m),
  }
  // Only variant names cross the provider boundary, never their SDK options.
  if (reasoning === false) model.variants = []
  if (reasoning === true && m.variants && typeof m.variants === 'object' && !Array.isArray(m.variants)) {
    const levels = Object.keys(m.variants).filter(k => /^[a-z0-9_-]{1,32}$/.test(k) && m.variants[k]?.disabled !== true)
    if (levels.length || Object.keys(m.variants).length) {
      model.variants = levels
      if (levels.includes(m.defaultEffort)) model.defaultEffort = m.defaultEffort
    }
  }
  return model
}

async function openProvider(manifest) {
  const {default: plugin} = await import(pathToFileURL(resolve(manifest.entry)).href)
  const factory = plugin?.server ?? plugin
  const hooks = await factory({magpie:{account:id=>id}})
  const cfg = {provider:{}}
  await hooks.config(cfg)
  const {auth, provider: source} = hooks
  const spec = cfg.provider[auth.provider]
  const method = auth.methods.find(m => m.type === 'api' && m.keyless)
  if (typeof method?.authorize !== 'function' || spec?.npm !== '@ai-sdk/openai' || source.id !== auth.provider ||
      typeof source.models !== 'function' || typeof auth.loader !== 'function') throw Error()
  return {auth, source, method, spec, hooks}
}

// One worker-owned process per provider. Concurrent first calls share login
// and discovery. Neither operation belongs to one particular stream.
let provider, login
async function signIn({auth, method, spec}) {
  const secrets = requestSecrets.getStore()
  const result = await method.authorize({}, {signal:AbortSignal.timeout(30000)})
  secrets.push(result?.key, result?.access, result?.refresh)
  if (result?.type !== 'success') {
    return {status:400,error:diagnostic(result?.error ?? result, result?.hint)}
  }
  const getAuth = async () => ({type:'api', key:result.key})
  const loader = await auth.loader(getAuth, spec) ?? {}
  secrets.push(loader.apiKey, ...new Headers(loader.headers).values())
  if (loader.error) return {error:diagnostic(loader.error, loader.hint)}
  return {getAuth, loader, key:loader.apiKey || result.key}
}

async function listModels(p, session, refresh) {
  if (session.listing) return session.listing
  session.listing = (async () => {
    const rows = await p.source.models(p.spec, {
      auth:await session.getAuth(), signal:AbortSignal.timeout(30000), refresh,
    })
    if (rows?.error && !rows.error.id) return {error:diagnostic(rows.error, rows.hint)}
    if (rows?.[Symbol.for('magpie.fellBack')]) {
      return {error:diagnostic(rows[Symbol.for('magpie.fellBackWhy')] || '模型目录暂不可用')}
    }
    const models = new Map()
    for (const [id, row] of Object.entries(rows ?? {})) {
      if (!id || !row || ['deprecated','disabled'].includes(row.status)) continue
      const text = row.capabilities?.output?.text ?? row.modalities?.output?.includes('text')
      if (text === false) continue
      if (row.api?.npm && row.api.npm !== '@ai-sdk/openai') continue
      const api = {id, url:p.spec.api, npm:p.spec.npm, ...row.api}
      models.set(id, {...row, id, providerID:p.auth.provider, api})
    }
    if (!models.size) return {error:diagnostic('供应商未返回可用模型')}
    session.models = models
    return {models:Array.from(models.values(), providerModel)}
  })()
  try { return await session.listing } finally { session.listing = undefined }
}

async function readUsage(p, session, signal) {
  const usage = await p.auth.usage(session.getAuth, p.spec, {signal})
  if (usage?.error) return {usageError:diagnostic(usage.error, usage.hint)}
  const rows = []
  if (usage?.user) rows.push({id:'账号',name:String(usage.user)})
  if (usage?.plan) rows.push({id:'方案',name:String(usage.plan)})
  const windows = []
  for (const w of usage?.windows ?? []) {
    const reset = typeof w.resetsAt === 'string' ? Date.parse(w.resetsAt) : w.resetsAt
    const date = new Date(reset)
    const amount = Number.isFinite(w.amount) ? String(w.amount) : ''
    const limit = Number.isFinite(w.limit) ? String(w.limit) : ''
    const balance = Number.isFinite(w.balance) ? String(w.balance) : ''
    const usedPercent = Number.isFinite(w.used) ? Math.round(w.used * 100) / 100 : undefined
    if (!amount && !limit && !balance && usedPercent === undefined) continue
    windows.push({
      label:String(w.name || '额度'), amount, limit, balance, unit:String(w.unit || ''),
      usedPercent, windowMinutes:tokens(Math.round(w.span / 60)),
      resetAt:Number.isFinite(reset) && Number.isFinite(date.valueOf()) ? date.toISOString() : undefined,
    })
  }
  return {rows, quota:{kind:'plugin',planType:String(usage?.plan || ''),windows}}
}

async function respond(p, session, call, output, signal, send, pending) {
  const {loader} = session
  const body = JSON.parse(call.Body)
  if (!session.models && body.model) {
    const result = await listModels(p, session, false)
    if (result.error) return send(result)
  }
  const model = session.models?.get(body.model)
  if (body.model && !model) return send({status:400,error:diagnostic('供应商未列出此模型，请刷新模型目录')})
  if (model) {
    const declared = providerModel(model)
    let reason
    if (declared.toolCalls === false && body.tools?.length) reason = '所选模型不支持工具调用'
    if (declared.imageInput === false && Array.isArray(body.input) &&
        body.input.some(item => Array.isArray(item?.content) && item.content.some(c => c?.type === 'input_image'))) {
      reason = '所选模型不支持图片输入'
    }
    if (declared.maxOutputTokens && body.max_output_tokens > declared.maxOutputTokens) reason = '请求超过模型输出上限'
    if (!declared.fast && ['fast','priority'].includes(body.service_tier)) reason = '所选模型不支持 Fast'
    if (reason) return send({status:400,error:diagnostic(reason)})
  }
  const base = loader.baseURL || model?.api?.url || p.spec.api
  const url = new URL(base.replace(/\/+$/, '') + '/responses')
  if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password) throw Error()
  const headers = new Headers({'content-type':'application/json'})
  if (session.key) headers.set('authorization', 'Bearer ' + session.key)
  new Headers(loader.headers).forEach((v,k) => headers.set(k,v))
  if (typeof p.hooks['chat.headers'] === 'function') {
    const out = {headers:{}}
    const provider = {source:'custom',info:p.spec,options:loader}
    const message = {id:'',sessionID:'',role:'user',time:{created:Date.now()},agent:'build',
      model:{providerID:p.auth.provider,modelID:model?.id}}
    await p.hooks['chat.headers']({model,provider,agent:'build',sessionID:'',message}, out)
    new Headers(out.headers).forEach((v,k) => {
      requestSecrets.getStore().push(v)
      headers.set(k,v)
    })
  }
  for (const k of ['host','connection','content-length','transfer-encoding']) headers.delete(k)
  let payload = call.Body
  const tier = model && ['priority','fast'].includes(body.service_tier) ? fastTier(model) : body.service_tier
  if ((model?.api?.id && model.api.id !== body.model) || tier !== body.service_tier) {
    body.model = model.api.id || body.model
    body.service_tier = tier
    payload = JSON.stringify(body)
  }
  signal.throwIfAborted()
  const fetcher = typeof loader.fetch === 'function' ? loader.fetch.bind(loader) : fetch
  const ctl = new AbortController()
  const res = await fetcher(url.href,{method:'POST',body:payload,signal:AbortSignal.any([signal,ctl.signal]),
    headers:Object.fromEntries(headers),redirect:'manual'})
  if (res.status === 401 && login === pending) login = undefined
  if (!res.ok) {
    const timeout = setTimeout(() => ctl.abort(), 3000)
    try {
      return send({status:res.status, error:await responseError(res), retryAfter:res.headers.get('retry-after')})
    } finally {
      clearTimeout(timeout)
    }
  }
  send({status:res.status,type:res.headers.get('content-type')?.split(';')[0]})
  if (res.body) await pipeline(Readable.fromWeb(res.body),output,{signal})
}

async function runProvider(manifest, call, output, signal, send) {
  provider ??= openProvider(manifest).catch(error => { provider = undefined; throw error })
  const p = await provider
  const hasUsage = typeof p.auth.usage === 'function'
  if (call.Kind === 'check') return send({hasUsage})
  // Keep the redaction list for this login even if another stream gets a 401.
  if (!login) {
    const secrets = []
    login = {secrets, session:requestSecrets.run(secrets, signIn, p)}
  }
  const pending = login
  let session
  try {
    try { session = await pending.session }
    finally { requestSecrets.getStore().push(...pending.secrets) }
    if (session.error) {
      if (login === pending) login = undefined
      return send(session)
    }
    signal.throwIfAborted()
    if (call.Kind === 'responses') return await respond(p, session, call, output, signal, send, pending)
    const refresh = !!session.models && (call.Refresh || call.Kind === 'probe')
    const result = call.Kind === 'usage' ? {} : {...await listModels(p, session, refresh)}
    if (result.error) return send(result)
    if (hasUsage && (call.Kind === 'probe' || call.Kind === 'usage')) {
      try { Object.assign(result, await readUsage(p,session,signal)) }
      catch (error) { result.usageError = diagnostic(error) }
    }
    send({...result,hasUsage})
  } catch (error) {
    if (login === pending && (!session || error?.signIn === 'expired')) login = undefined
    throw error
  }
}

async function run({manifest, provider, settings, data, call}, output, signal) {
  let sent = false
  function send(value) {
    output.write(JSON.stringify(value) + '\n')
    sent = true
  }
  try {
    if (provider) return await runProvider(manifest, call, output, signal, send)
    const {default:plugin} = await import(pathToFileURL(resolve(manifest.entry)).href)
    const kind = call.Kind
    if (kind === 'check') {
      for (const group of ['commands','tools']) {
        for (const a of manifest[group] ?? []) {
          if (!Object.hasOwn(plugin[group],a.id) || typeof plugin[group][a.id] !== 'function') throw Error()
        }
      }
      return send({})
    }
    const shared = {settings:settings ?? {},data}
    if (kind === 'event') {
      const result = await plugin.event({...shared,event:{id:call.EventID,status:call.ID,at:call.At}})
      return send(result?.error ? {error:diagnostic(result.error, result.hint)} : {})
    }
    const action = (kind==='command' ? plugin.commands : plugin.tools)[call.ID]
    const {title,text,rows,error,hint} = await action({...shared,directory:call.Directory,workspace:call.Workspace,input:call.Input})
    send(error ? {error:diagnostic(error,hint)} : {title,text,rows})
  } catch (error) {
    if (!sent && !signal.aborted) send({error:diagnostic(error)})
    else if (sent) output.destroy()
  }
}

async function read(stream) {
  let input = ''
  stream.setEncoding('utf8')
  for await (const part of stream) input += part
  return JSON.parse(input)
}

if (process.argv[1] === 'serve') {
  // fd 3 is an inherited Unix listener. EOF on stdin means the worker exited.
  process.stdin.on('end', () => process.exit(0)).resume()
  createServer(async (req,res) => {
    const ctl = new AbortController()
    res.on('close', () => { if (!res.writableFinished) ctl.abort() })
    try {
      await requestSecrets.run([], run, await read(req), res, ctl.signal)
      res.end()
    } catch { res.destroy() }
  }).listen({fd:3})
} else {
  await requestSecrets.run([], run, await read(process.stdin), process.stdout, AbortSignal.timeout(45000))
}
