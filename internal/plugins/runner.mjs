import {pathToFileURL} from 'node:url'
import {resolve} from 'node:path'
import {Readable} from 'node:stream'
import {pipeline} from 'node:stream/promises'

console.log = console.error
let input = ''
process.stdin.setEncoding('utf8')
for await (const part of process.stdin) input += part
const {manifest, provider, settings, data, call} = JSON.parse(input)
const kind = call.Kind
let sent = false
function send(value) {
  process.stdout.write(JSON.stringify(value) + '\n')
  sent = true
}

// Only these public fields enter the result frame. Never serialize an exception,
// headers, a failed response body or stderr. The worker filters the text again.
const secrets = []
function diagnostic(error, hint) {
  // JSON parse errors may quote sensitive input.
  if (error instanceof SyntaxError) return {}
  function field(text) {
    if (typeof text !== 'string' || text.length > 8192) return ''
    for (const secret of secrets) {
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

async function runProvider(plugin) {
  const factory = plugin?.server ?? plugin
  const hooks = await factory({})
  const cfg = {}
  await hooks.config(cfg)
  const {auth, provider: source} = hooks
  const spec = cfg.provider[auth.provider]
  const method = auth.methods.find(m => m.type === 'api' && m.keyless)
  if (!method || spec?.npm !== '@ai-sdk/openai' || source.id !== auth.provider ||
      typeof source.models !== 'function' || typeof auth.loader !== 'function') throw Error()
  if (kind === 'check') return send({})

  const signal = AbortSignal.timeout(30000)
  const result = await method.authorize({}, {signal})
  secrets.push(result?.key, result?.access, result?.refresh)
  // An explicit authorization rejection needs user action. Avoid retrying it
  // as an unavailable service when it reaches a running session.
  if (result?.type !== 'success') return send({status:400,error:diagnostic(result?.error ?? result, result?.hint)})
  const getAuth = async () => ({type:'api', key:result.key})
  const loader = await auth.loader(getAuth,spec)
  secrets.push(loader?.apiKey)
  if (loader?.error) return send({error:diagnostic(loader.error, loader.hint)})
  if (kind === 'models' || kind === 'probe') {
    const rows = await source.models(spec,{auth:await getAuth(),signal})
    if (rows?.error && !rows.error.id) return send({error:diagnostic(rows.error, rows.hint)})
    const models = Object.values(rows).filter(m=>m.id && m.status!=='disabled').map(m=>({
      id:m.id, name:m.name || m.id, contextWindow:m.limit?.context
    }))
    const details = []
    let usageError
    if (kind === 'probe' && typeof auth.usage === 'function') {
      try {
        const usage = await auth.usage(getAuth, spec, {signal})
        if (usage?.user) details.push({id:'账号',name:String(usage.user)})
        if (usage?.plan) details.push({id:'方案',name:String(usage.plan)})
        for (const window of usage?.windows ?? []) {
          const fields = []
          if (Number.isFinite(window.used)) fields.push('已用 ' + Number(window.used.toFixed(2)) + '%')
          if (Number.isFinite(window.balance)) fields.push('余额 ' + window.balance + ' ' + (window.unit ?? ''))
          if (Number.isFinite(window.resetsAt)) fields.push(new Date(window.resetsAt).toISOString() + ' 重置')
          if (fields.length) details.push({id:String(window.name || '额度'),name:fields.join(' · ')})
        }
        if (usage?.error) usageError = diagnostic(usage.error, usage.hint)
      } catch (error) { usageError = diagnostic(error) }
    }
    return send({models,rows:details,usageError})
  }

  const url = (loader.baseURL ?? spec.api).replace(/\/+$/, '') + '/responses'
  const controller = new AbortController()
  const res = await loader.fetch(url,{method:'POST',body:call.Body,signal:controller.signal,
    headers:{'content-type':'application/json'}})
  if (!res.ok) {
    const timeout = setTimeout(() => controller.abort(), 3000)
    try {
      return send({status:res.status, error:await responseError(res)})
    } finally {
      clearTimeout(timeout)
    }
  }
  send({status:res.status,type:res.headers.get('content-type')?.split(';')[0]})
  if (res.body) await pipeline(Readable.fromWeb(res.body),process.stdout)
}

async function run() {
  const {default:plugin} = await import(pathToFileURL(resolve(manifest.entry)).href)
  if (provider) return runProvider(plugin)
  if (kind === 'check') {
    for (const group of ['commands','tools']) {
      for (const a of manifest[group] ?? []) {
        if (!Object.hasOwn(plugin[group],a.id) || typeof plugin[group][a.id] !== 'function') throw Error()
      }
    }
    if (manifest.events?.length && typeof plugin.event !== 'function') throw Error()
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
}

try {
  await run()
} catch (error) {
  // Once an HTTP response starts, stdout belongs exclusively to its body.
  if (sent) process.exitCode = 1
  else send({error:diagnostic(error)})
}
