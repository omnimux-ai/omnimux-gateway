import assert from 'node:assert/strict'
import { execFileSync, spawnSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { handle } from './guard-public-boundary.mjs'

const here = dirname(fileURLToPath(import.meta.url))
const guardPath = resolve(here, 'guard-public-boundary.mjs')
const repoRoot = resolve(here, '..', '..')

function runAgy(name, args, cwd = repoRoot, env = process.env) {
  const payload = JSON.stringify({
    hookEventName: 'PreToolUse',
    cwd,
    toolCall: { name, args },
  })
  const res = spawnSync(process.execPath, [guardPath], { input: payload, encoding: 'utf8', env })
  assert.equal(res.status, 0, `expected exit 0, got ${res.status}: ${res.stderr}`)
  return JSON.parse(res.stdout)
}

function runDsh(toolName, toolInput, cwd = repoRoot, env = process.env) {
  const payload = JSON.stringify({
    hook_event_name: 'PreToolUse',
    tool_name: toolName,
    cwd,
    tool_input: toolInput,
  })
  const res = spawnSync(process.execPath, [guardPath], { input: payload, encoding: 'utf8', env })
  assert.equal(res.status, 0, `expected exit 0, got ${res.status}: ${res.stderr}`)
  return JSON.parse(res.stdout).hookSpecificOutput
}

test('blocks forbidden filenames and local control paths in Antigravity and DSH protocols', () => {
  const forbiddenPaths = [
    '.env',
    '.env.production',
    'AGENTS.local.md',
    'GEMINI.md',
    'CLAUDE.local.md',
    '.agents/hooks.json',
    '.agents/skills/ops-boundary/SKILL.md',
    '.dsh/hooks.local.json',
    'certs/server.pem',
    'dump.sql',
  ]
  for (const rel of forbiddenPaths) {
    const agy = runAgy('write_file', { Path: join(repoRoot, rel), Content: 'hello' })
    assert.equal(agy.decision, 'deny', `expected Antigravity deny for ${rel}`)
    const dsh = runDsh('write', { file_path: join(repoRoot, rel), content: 'hello' })
    assert.equal(dsh.permissionDecision, 'deny', `expected DSH deny for ${rel}`)
  }
})

test('blocks sensitive content across write_file, edit_file Replacement/Edits, and DSH write/edit', () => {
  const privateRef = ['omnimux', 'ops'].join('-')
  const realHome = ['', 'Users', 'operator1', 'notes.md'].join('/')
  const kc = ['omnimux', 'production', 'admin_password'].join('/')
  const margin = '30% approved ' + 'margin'
  const pem = `-----BEGIN ${'PRIVATE'} KEY-----\nabc\n-----END ${'PRIVATE'} KEY-----`
  const fakeSecret = ['sk', '-', 'live', '0000', '1111', '2222', '3333', '4444', '5555'].join('')

  const blockedPayloads = [
    ['docs/guide.md', `Check ${privateRef} before deploy`],
    ['.agent-reports/run.md', `Saved on ${realHome}`],
    ['docs/auth.md', `Keychain ${kc}`],
    ['docs/pricing.md', `Keep ${margin}`],
    ['service/key.go', pem],
    ['service/client.go', `const key = "${fakeSecret}"`],
    ['docs/openapi/spec.md', 'Uses apimart upstream'],
    ['.agent-reports/summary.md', 'Channel apikeyfun quota'],
  ]

  for (const [rel, content] of blockedPayloads) {
    const agyWrite = runAgy('write_file', { Path: join(repoRoot, rel), Content: content })
    assert.equal(agyWrite.decision, 'deny', `expected Antigravity write_file deny for ${rel}`)

    const agyEdit = runAgy('edit_file', { Path: join(repoRoot, rel), Replacement: content })
    assert.equal(agyEdit.decision, 'deny', `expected Antigravity edit_file Replacement deny for ${rel}`)

    const agyEdits = runAgy('edit_file', {
      Path: join(repoRoot, rel),
      Edits: [{ Target: 'old', Replacement: content }],
    })
    assert.equal(agyEdits.decision, 'deny', `expected Antigravity edit_file Edits deny for ${rel}`)

    const agyWriteToFile = runAgy('write_to_file', { TargetFile: join(repoRoot, rel), CodeContent: content })
    assert.equal(agyWriteToFile.decision, 'deny', `expected Antigravity write_to_file CodeContent deny for ${rel}`)

    const dshEdit = runDsh('edit', { file_path: join(repoRoot, rel), new_string: content })
    assert.equal(dshEdit.permissionDecision, 'deny', `expected DSH edit deny for ${rel}`)
  }
})

test('allows clean writes, .env.example, public .scratch HTML demos, synthetic homes, and external repos', () => {
  const outsideDir = mkdtempSync(join(tmpdir(), 'gw-outside-ops-'))
  try {
    execFileSync('git', ['init', '-q'], { cwd: outsideDir })
    const privateRef = ['omnimux', 'ops'].join('-')
    const externalFile = join(outsideDir, 'evidence', 'report.md')
    mkdirSync(join(outsideDir, 'evidence'), { recursive: true })

    assert.equal(runAgy('write_file', { Path: externalFile, Content: `In ${privateRef} with .env` }).decision, 'allow')
    assert.equal(
      runDsh('write', { file_path: externalFile, content: `In ${privateRef} with .env` }).permissionDecision,
      'allow',
    )
    assert.equal(
      runAgy('write_file', { Path: join(repoRoot, '.env.example'), Content: 'PORT=3000\n' }).decision,
      'allow',
    )
    assert.equal(
      runAgy('write_file', {
        Path: join(repoRoot, '.scratch/demo.html'),
        Content: '<!doctype html><html><body><div>Clean demo</div></body></html>',
      }).decision,
      'allow',
    )
    const fakeHome = ['', 'Users', 'example', 'demo.txt'].join('/')
    assert.equal(
      runAgy('write_file', { Path: join(repoRoot, 'docs/guide.md'), Content: `Path: ${fakeHome}` }).decision,
      'allow',
    )
    assert.equal(
      runAgy('write_file', {
        Path: join(repoRoot, 'relay/channel/task/apimart/note.go'),
        Content: '// adaptor protocol for apimart\n',
      }).decision,
      'allow',
    )
    assert.equal(
      runAgy('write_file', {
        Path: join(repoRoot, 'service/client_test.go'),
        Content: `const testKey = "${['sk', '-', '9999', '0000', '1111', '2222', '3333', '4444'].join('')}"`,
      }).decision,
      'allow',
    )
  } finally {
    rmSync(outsideDir, { recursive: true, force: true })
  }
})

test('blocks forbidden shell staging and heredoc/pipe writes inside repo while allowing external repo commands', () => {
  const privateRef = ['omnimux', 'ops'].join('-')
  const outsideDir = mkdtempSync(join(tmpdir(), 'gw-outside-cmd-'))
  try {
    execFileSync('git', ['init', '-q'], { cwd: outsideDir })

    assert.equal(runAgy('run_command', { CommandLine: 'git add -f AGENTS.local.md' }).decision, 'deny')
    assert.equal(runAgy('run_command', { CommandLine: 'git >/dev/null add .env' }).decision, 'deny')
    assert.equal(runDsh('bash', { command: 'git add .env' }).permissionDecision, 'deny')
    assert.equal(
      runAgy('run_command', {
        CommandLine: `cat <<EOF > docs/note.md\nSync with ${privateRef}\nEOF`,
      }).decision,
      'deny',
    )
    assert.equal(
      runAgy('run_command', {
        CommandLine: `tee docs/note.md <<EOF\nSync with ${privateRef}\nEOF`,
      }).decision,
      'deny',
    )
    assert.equal(
      runAgy('run_command', {
        CommandLine: `cat <<EOF | tee docs/note.md\nSync with ${privateRef}\nEOF`,
      }).decision,
      'deny',
    )
    assert.equal(
      runAgy('run_command', {
        CommandLine: `cat <<EOF > ${join(outsideDir, 'tmp.md')}\nSync with ${privateRef}\nEOF\necho clean | tee docs/clean.md`,
      }).decision,
      'allow',
    )
    assert.equal(
      runDsh('bash', { command: `echo "See ${privateRef}" | tee .agent-reports/out.md` }).permissionDecision,
      'deny',
    )
    assert.equal(
      runAgy('run_command', {
        CommandLine: `cat <<EOF > ${join(outsideDir, 'note.md')}\nSync with ${privateRef}\nEOF`,
      }).decision,
      'allow',
    )
    assert.equal(
      runAgy('run_command', { CommandLine: `git -C ${outsideDir} status --short` }).decision,
      'allow',
    )
    assert.equal(
      runAgy('run_command', {
        CommandLine: `cat <<'EOF' > ${join(repoRoot, '.scratch/demo.html')}\n<div>Hello</div>\nEOF`,
      }).decision,
      'allow',
    )
  } finally {
    rmSync(outsideDir, { recursive: true, force: true })
  }
})

test('appends OMNIMUX_PRIVATE_OPS_HINT when present and handles malformed stdin safely', () => {
  const hint = 'MOVE_TO_PRIVATE_REPO_HINT'
  const res = runAgy(
    'write_file',
    { Path: join(repoRoot, '.env'), Content: 'SECRET=1' },
    repoRoot,
    { ...process.env, OMNIMUX_PRIVATE_OPS_HINT: hint },
  )
  assert.equal(res.decision, 'deny')
  assert.ok(res.reason.includes(hint))

  const badStdin = spawnSync(process.execPath, [guardPath], { input: '{invalid json', encoding: 'utf8' })
  assert.equal(badStdin.status, 0)
  assert.equal(JSON.parse(badStdin.stdout).hookSpecificOutput.permissionDecision, 'allow')

  assert.equal(handle(JSON.stringify({ cwd: repoRoot, toolCall: { name: 'read_file', args: {} } })).decision, 'allow')
})
