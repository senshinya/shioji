import {pathToFileURL} from 'node:url'
import {resolve} from 'node:path'
import {Readable} from 'node:stream'
import {pipeline} from 'node:stream/promises'

console.log = console.error
let input = ''
process.stdin.setEncoding('utf8')
for await (const part of process.stdin) input += part
const {manifest, provider, settings, data, call} = JSON.parse(input)
const module = await import(pathToFileURL(resolve(manifest.entry)).href)
const plugin = module.default
const kind = call.Kind
function send(value) {
  process.stdout.write(JSON.stringify(value) + '\n')
}
if (provider) {
  const factory = plugin?.server ?? plugin
  const hooks = await factory({})
  const cfg = {}
  await hooks.config(cfg)
  const {auth, provider: source} = hooks
  const spec = cfg.provider[auth.provider]
  const method = auth.methods.find(m => m.type === 'api' && m.keyless)
  if (!method || spec?.npm !== '@ai-sdk/openai' || source.id !== auth.provider ||
      typeof source.models !== 'function' || typeof auth.loader !== 'function') throw Error()
  if (kind === 'check') {
    send({})
  } else {
    const signal = AbortSignal.timeout(30000)
    const result = await method.authorize({}, {signal})
    if (result.type !== 'success') throw Error()
    const getAuth = async () => ({type:'api', key:result.key})
    const loader = await auth.loader(getAuth,spec)
    if (kind === 'models' || kind === 'probe') {
      const rows = await source.models(spec,{auth:await getAuth(),signal})
      const models = Object.values(rows).filter(m=>m.id && m.status!=='disabled').map(m=>({
        id:m.id, name:m.name || m.id, contextWindow:m.limit?.context
      }))
      const details = []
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
          if (usage?.error) details.push({id:'额度',name:'暂时无法读取'})
        } catch { details.push({id:'额度',name:'暂时无法读取'}) }
      }
      send({models,rows:details})
    } else {
      const url = (loader.baseURL ?? spec.api).replace(/\/+$/, '') + '/responses'
      const res = await loader.fetch(url,{method:'POST',body:call.Body,signal:new AbortController().signal,
        headers:{'content-type':'application/json'}})
      send({status:res.status,type:res.headers.get('content-type')?.split(';')[0]})
      if (res.ok && res.body) await pipeline(Readable.fromWeb(res.body),process.stdout)
    }
  }
} else if (kind === 'check') {
  for (const group of ['commands','tools']) {
    for (const a of manifest[group] ?? []) {
      if (!Object.hasOwn(plugin[group],a.id) || typeof plugin[group][a.id] !== 'function') throw Error()
    }
  }
  if (manifest.events?.length && typeof plugin.event !== 'function') throw Error()
  send({})
} else {
  const shared = {settings:settings ?? {},data}
  if (kind === 'event') {
    await plugin.event({...shared,event:{id:call.EventID,status:call.ID,at:call.At}})
    send({})
  } else {
    const action = (kind==='command' ? plugin.commands : plugin.tools)[call.ID]
    const {title,text,rows} = await action({...shared,directory:call.Directory,workspace:call.Workspace,input:call.Input})
    send({title,text,rows})
  }
}
