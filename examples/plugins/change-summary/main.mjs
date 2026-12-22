import {execFile} from 'node:child_process'
import {writeFile} from 'node:fs/promises'
import {join} from 'node:path'
import {promisify} from 'node:util'

async function summary({directory, settings}) {
  const args = ['diff', '--no-ext-diff', '--no-textconv', '--stat']
  if (settings.staged === 'true') args.push('--cached')
  args.push('--', '.')
  const {stdout} = await promisify(execFile)('git', args, {
    cwd: directory, timeout: 10000, maxBuffer: 128 * 1024
  })
  return {title: settings.title || '变更摘要', text: stdout.trim() || '没有可显示的变更'}
}

export default {
  commands: {summary},
  tools: {summary},
  async event({data, event}) {
    await writeFile(join(data, 'last-event.json'), JSON.stringify(event), {mode: 0o600})
  }
}
