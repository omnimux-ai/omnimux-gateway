#!/usr/bin/env node
/**
 * scripts/ops/guard-worktree.test.mjs
 * Behavioural tests for scripts/ops/guard-worktree.mjs (PreToolUse guard).
 *
 * Run: node scripts/ops/guard-worktree.test.mjs
 */

import { execFileSync, spawnSync } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, posix, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { isProtectedScope } from './guard-worktree.mjs'

const here = dirname(fileURLToPath(import.meta.url))
const guard = resolve(here, 'guard-worktree.mjs')
const repo = resolve(here, '..', '..')

/**
 * Fixtures hang off the checkout this test file lives in, so the same suite
 * exercises the guard in the primary checkout and inside a linked worktree.
 * The tracked anchors are files that exist on main, plus one wallet/UI file
 * that only exists on branches that carry the protected frontend paths.
 */
function firstTracked(candidates) {
  for (const candidate of candidates) {
    const absolute = resolve(repo, candidate)
    if (!existsSync(absolute)) continue
    const res = spawnSync('git', ['ls-files', '--error-unmatch', '--', absolute], {
      cwd: repo,
      encoding: 'utf8',
    })
    if (res.status === 0) return candidate
  }
  throw new Error(`no tracked fixture file found under ${repo}`)
}

const TRACKED_GO_FILE = firstTracked(['relay/common/relay_info.go'])
const PROTECTED_UI_FILE = firstTracked([
  'web/src/features/wallet/index.ts',
  'web/src/components/ui/button.tsx',
])

/** A registered sibling worktree, when one exists; from a linked worktree the
 *  primary checkout's .worktrees directory is one level up. */
const LINKED_WORKTREE = (() => {
  const rel = spawnSync('git', ['rev-parse', '--path-format=absolute', '--git-common-dir'], {
    cwd: repo,
    encoding: 'utf8',
  })
  const gitDir = String(rel.stdout || '').trim()
  const dir = gitDir ? resolve(gitDir, '..', '.worktrees') : resolve(repo, '.worktrees')
  try {
    return readdirSync(dir, { withFileTypes: true })
      .filter((entry) => entry.isDirectory() && existsSync(join(dir, entry.name, '.git')))
      .map((entry) => entry.name)[0]
  } catch {
    return undefined
  }
})()

function run(toolName, cwd, toolInput, env) {
  const payload = JSON.stringify({
    hook_event_name: 'PreToolUse',
    tool_name: toolName,
    cwd,
    tool_input: toolInput,
  })
  const res = spawnSync('node', [guard], { input: payload, encoding: 'utf8', env: env || process.env })
  if (res.status !== 0) throw new Error(`guard exited ${res.status}: ${res.stderr}`)
  return JSON.parse(res.stdout).hookSpecificOutput
}

function write(path, cwd = repo) {
  return run('write', cwd, { file_path: path })
}

function edit(path, cwd = repo) {
  return run('edit', cwd, { file_path: path })
}

function bash(command, cwd = repo) {
  return run('bash', cwd, { command })
}

/**
 * Whether this suite runs in the primary checkout. The primary-checkout cases
 * assert refusals; the same refusals are correct only outside a linked worktree,
 * because a worktree is exactly the place the guard lets work happen.
 */
const IS_PRIMARY_CHECKOUT = (() => {
  const common = spawnSync('git', ['rev-parse', '--path-format=absolute', '--git-common-dir'], {
    cwd: repo,
    encoding: 'utf8',
  })
  const gitDir = spawnSync('git', ['rev-parse', '--absolute-git-dir'], { cwd: repo, encoding: 'utf8' })
  return String(common.stdout || '').trim() === String(gitDir.stdout || '').trim()
})()

const cases = [
  // --- primary checkout only: tracked files must be refused ---
  ...(IS_PRIMARY_CHECKOUT
    ? [
        ['tracked Go source', () => edit(TRACKED_GO_FILE), 'deny'],
        ['tracked file (absolute path)', () => write(resolve(repo, TRACKED_GO_FILE)), 'deny'],
        ['tracked root contract file', () => edit('AGENTS.md'), 'deny'],
        ['this guard itself (untracked, protected dir)', () => edit('scripts/ops/guard-worktree.mjs'), 'deny'],
        ['new file in docs/', () => write('docs/ops/probe-new-page-zh.md'), 'deny'],
        ['new file in .github/', () => write('.github/workflows/probe.yml'), 'deny'],
        ['new file in deploy/', () => write('deploy/geminix/probe.sh'), 'deny'],
        ['relative cwd still resolves the target', () => run('write', '.', { file_path: 'docs/ops/probe-cwd-relative.md' }), 'deny'],
        ['relative cwd payload still denies a tracked file', () => run('edit', '.', { file_path: TRACKED_GO_FILE }), 'deny'],
        ['foreign cwd payload still denies a tracked absolute path', () => run('edit', '/tmp', { file_path: resolve(repo, 'AGENTS.md') }), 'deny'],
        ['tracked file in protected web/ feature dir is refused', () => edit(PROTECTED_UI_FILE), 'deny'],
      ]
    : [
        ['this suite runs inside a linked worktree, where tracking is irrelevant', () => edit(TRACKED_GO_FILE), 'allow'],
      ]),

  // --- linked worktrees are fully exempt (checked from either location) ---
  ...(LINKED_WORKTREE
    ? [
        ['tracked file inside linked worktree', () => edit(resolve(repo, '.worktrees', LINKED_WORKTREE, TRACKED_GO_FILE)), 'allow'],
        ['new docs file inside linked worktree', () => write(resolve(repo, '.worktrees', LINKED_WORKTREE, 'docs/ops/probe.md')), 'allow'],
      ]
    : []),

  // --- exemptions that hold in both locations ---
  ['untracked draft at repo root', () => write('probe-draft.md'), 'allow'],
  ['ephemeral node_modules path', () => write('web/node_modules/probe/index.js'), 'allow'],
  ['ephemeral tmp path', () => write('.tmp/guard-omnimux/probe.mjs'), 'allow'],
  ['path outside any Git repository', () => write('/tmp/probe-outside.md'), 'allow'],
  ['untracked draft in protected working tree dir is allowed', () => write('web/src/routes/probe-draft.tsx'), 'allow'],

  // --- bash guard: the primary checkout's HEAD may not leave main ---
  ...(IS_PRIMARY_CHECKOUT
    ? [
        ['switch to another branch', () => bash('git switch feat/other'), 'deny'],
        ['checkout spelling of the same switch', () => bash('git checkout feat/other'), 'deny'],
        ['switch -c creates nothing in the primary', () => bash('git switch -c feat/new'), 'deny'],
        ['checkout -b is refused', () => bash('git checkout -b feat/new'), 'deny'],
        ['detaching HEAD is refused', () => bash('git switch --detach'), 'deny'],
        ['checking out a commit is refused', () => bash('git checkout HEAD~2'), 'deny'],
        ['switching to the branch already checked out is still refused', () => bash('git checkout main'), 'deny'],
        ['chained switch after an allowed command is caught', () => bash('git fetch origin && git switch feat/other'), 'deny'],
        ['quoted mention of switch is not a command', () => bash('echo "git switch feat/other"'), 'allow'],
        ['file restore with -- is not a switch', () => bash('git checkout -- relay/common/relay_info.go'), 'allow'],
        ['file restore by path is not a switch', () => bash('git checkout relay/common/relay_utils.go'), 'allow'],
        ['branch listing is not a switch', () => bash('git branch --list "feat/*"'), 'allow'],
        ['creating a branch without switching is not a switch', () => bash('git branch feat/other'), 'allow'],
        ['branch deletion is not a HEAD move', () => bash('git branch -D feat/other'), 'allow'],
        [
          'operator override releases the switch',
          () => run('bash', repo, { command: 'git switch feat/other' }, { ...process.env, OMNIMUX_ALLOW_BRANCH_SWITCH: '1' }),
          'allow',
        ],
      ]
    : [
        ['this suite runs inside a linked worktree, where switching is the workflow', () => bash('git switch feat/other'), 'allow'],
        ['creating a branch inside a linked worktree is allowed', () => bash('git switch -c feat/other'), 'allow'],
      ]),

  // --- bash guard: shell writes get the same verdict as edit/write ---
  ...(IS_PRIMARY_CHECKOUT
    ? [
        ['redirect into a protected dir', () => bash('cat > docs/product/probe.md <<EOF\nhi\nEOF'), 'deny'],
        ['append into a protected dir', () => bash('printf hi >> scripts/ops/probe.mjs'), 'deny'],
        ['cp into a protected dir', () => bash('cp /tmp/a.html docs/product/probe.html'), 'deny'],
        ['mkdir under a protected dir', () => bash('mkdir -p scripts/ops/probe-dir'), 'deny'],
        ['ln into a protected dir', () => bash('ln -s /tmp/x .agents/rules/probe'), 'deny'],
        ['tee into a protected dir', () => bash('echo hi | tee docs/ops/probe.md'), 'deny'],
        ['touch a protected dir file', () => bash('touch deploy/geminix/probe.sh'), 'deny'],
        ['mv a tracked file into a protected dir', () => bash(`mv ${TRACKED_GO_FILE} docs/probe.go`), 'deny'],
        ['sed -i rewrites a tracked file', () => bash(`sed -i 's/a/b/' ${TRACKED_GO_FILE}`), 'deny'],
        ['dd of= a protected dir', () => bash('dd if=/dev/zero of=deploy/geminix/probe.bin count=1'), 'deny'],
        ['chained redirect after an allowed command is caught', () => bash('git status --short && echo x > docs/ops/probe.md'), 'deny'],
      ]
    : [
        ['linked worktree: a protected-dir redirect is the normal workflow', () => bash('cat > docs/product/probe.md <<EOF\nhi\nEOF'), 'allow'],
      ]),

  // --- bash guard: ordinary commands must not be mistaken for writes ---
  ['redirect to /dev/null', () => bash('go build ./... > /dev/null'), 'allow'],
  ['descriptor duplication is not a file', () => bash('make test 2>&1 | tail -5'), 'allow'],
  ['redirect outside the repository', () => bash('npm run build > /tmp/omnimux-build.log'), 'allow'],
  ['redirect into gitignored scratch', () => bash('cat > .scratch/probe.md <<EOF\nhi\nEOF'), 'allow'],
  ['a > inside a quoted message is not a redirect', () => bash('echo "fix: a > b"'), 'allow'],
  ['push to upstream is refused', () => bash('git push upstream feat/demo'), 'deny'],
  ['push --force-with-lease to upstream is refused', () => bash('git push --force-with-lease upstream feat/demo'), 'deny'],
  ['push --repo upstream is refused', () => bash('git push --repo upstream feat/demo'), 'deny'],
  ['push --repo=upstream is refused', () => bash('git push --repo=upstream feat/demo'), 'deny'],
  ['push --repo=origin main is refused', () => bash('git push --repo=origin main'), 'deny'],
  ['push --repo origin HEAD:main is refused', () => bash('git push --repo origin HEAD:main'), 'deny'],
  ['push --repo=origin feat/demo stays allowed', () => bash('git push --repo=origin feat/demo'), 'allow'],
  ['push with redirect to upstream is refused', () => bash('git push >/dev/null upstream feat/demo'), 'deny'],
  ['push to main is refused', () => bash('git push origin main'), 'deny'],
  ['push --all is refused', () => bash('git push --all origin'), 'deny'],
  ['push --mirror is refused', () => bash('git push --mirror origin'), 'deny'],
  ['push --force-with-lease to main is refused', () => bash('git push --force-with-lease origin main'), 'deny'],
  ['push --force-if-includes to main is refused', () => bash('git push --force-if-includes origin main'), 'deny'],
  ['push --signed to main is refused', () => bash('git push --signed origin main'), 'deny'],
  ['push HEAD:main is refused', () => bash('git push origin HEAD:main'), 'deny'],
  ['force push to main is refused', () => bash('git push --force origin main'), 'deny'],
  ['push feature branch to origin stays allowed', () => bash('git push -u origin feat/demo'), 'allow'],
  ['push --force-with-lease feature branch stays allowed', () => bash('git push --force-with-lease origin feat/demo'), 'allow'],
  ['a quoted redirect mention is not a command', () => bash('echo "cat > docs/ops/probe.md"'), 'allow'],
  ['sed without -i only prints', () => bash(`sed 's/a/b/' ${TRACKED_GO_FILE}`), 'allow'],
  ['grep with a pattern containing > stays a read', () => bash('grep -n "=>" relay/common/relay_info.go'), 'allow'],
  ['untracked draft redirect at repo root is still allowed', () => bash('echo hi > probe-draft.md'), 'allow'],
  ['a heredoc body is data, not a command', () => bash('cat > .scratch/probe.sh <<EOF\nmkdir -p docs/probe\necho hi > docs/probe.md\nEOF'), 'allow'],
  ['a quoted heredoc delimiter also ends the body', () => bash("cat > .scratch/probe.md <<'EOF'\nx > docs/probe.md\nEOF"), 'allow'],
  ['a heredoc delimiter with tabs is recognised', () => bash('cat > docs/ops/probe.md <<-EOF\n\thi\n\tEOF'), 'expect-primary-deny'],
  ['nested shell writes are read as commands', () => bash('bash -c "echo hi > docs/ops/probe.md"'), 'expect-nested-shell'],
  ['combined -lc flag is still a nested shell', () => bash('bash -lc "cat > docs/ops/probe.md"'), 'expect-nested-shell'],
  ['nested shell without a write stays allowed', () => bash('bash -c "git status --short"'), 'allow'],

  // --- bash guard: destructive resets against unpushed work ---
  ['git reset --hard', () => bash('git reset --hard HEAD~1'), 'expect-unpushed-or-allow'],
  ['harmless bash command', () => bash('git status --short'), 'allow'],
  ['quoted mention of reset --hard is not a command', () => bash('echo "git reset --hard"'), 'allow'],
  ['empty payload stays allowed', () => run('bash', repo, {}), 'allow'],
  ['empty file_path is ignored', () => run('write', repo, { file_path: '' }), 'allow'],
]

const PRIMARY_REPO_NAME = (() => {
  const res = spawnSync('git', ['rev-parse', '--path-format=absolute', '--git-common-dir'], {
    cwd: repo,
    encoding: 'utf8',
  })
  const common = String(res.stdout || '').trim().replace(/\\/g, '/').replace(/\/+$/, '')
  const base = common.endsWith('/.git') ? common.slice(0, -'/.git'.length) : repo
  return posix.basename(base.replace(/\\/g, '/').replace(/\/+$/, ''))
})()

let failed = 0
let total = 0
for (const [name, fn, expected] of cases) {
  total += 1
  const result = fn()
  const decision = result.permissionDecision
  let ok
  if (expected === 'expect-tracked-or-untracked-denial') {
    // The file is tracked in some checkouts and absent in others; both are denials.
    ok = decision === 'deny'
  } else if (expected === 'expect-nested-shell' || expected === 'expect-primary-deny') {
    // A nested shell's write, and a heredoc targeting a protected dir, are only
    // refusals where the write guard applies at all.
    ok = decision === (IS_PRIMARY_CHECKOUT ? 'deny' : 'allow')
  } else if (expected === 'expect-unpushed-or-allow') {
    // Denies only while the branch really carries commits not on origin/main.
    const count = spawnSync('git', ['rev-list', '--count', 'origin/main..HEAD'], { cwd: repo, encoding: 'utf8' })
    const unpushed = Number(String(count.stdout || '0').trim()) || 0
    ok = decision === (unpushed > 0 ? 'deny' : 'allow')
  } else {
    ok = decision === expected
  }
  if (!ok) failed += 1
  const reason = decision === 'deny' ? ` — ${String(result.permissionDecisionReason).split('\n')[0].slice(0, 60)}` : ''
  console.log(`${ok ? 'ok  ' : 'FAIL'}  ${name}: ${decision}${reason}`)
}

// --- isProtectedScope fallback branch: dynamic repo-name derivation ---
const fallbackTmp = mkdtempSync(join(tmpdir(), 'guard-worktree-fallback-'))
try {
  const nonGitDir = join(fallbackTmp, 'non-git')
  const customRepoDir = join(fallbackTmp, 'custom-checkout')
  mkdirSync(nonGitDir)
  mkdirSync(customRepoDir)
  const initRes = spawnSync('git', ['init', '-q'], { cwd: customRepoDir, encoding: 'utf8' })
  if (initRes.status !== 0) {
    throw new Error(`git init failed for fallback test fixture: ${initRes.stderr}`)
  }

  const scopeCases = [
    [
      'isProtectedScope fallback (scriptRepo): strips repo dir name so ancestor docs/ is ignored',
      () => isProtectedScope(`/alias/docs/${PRIMARY_REPO_NAME}/probe-draft.md`, nonGitDir),
      false,
    ],
    [
      'isProtectedScope fallback (scriptRepo): protected subdir under repo dir name is caught',
      () => isProtectedScope(`/alias/other/${PRIMARY_REPO_NAME}/docs/probe.md`, nonGitDir),
      true,
    ],
    [
      'isProtectedScope fallback (scriptRepo): protected root file under repo dir name is caught',
      () => isProtectedScope(`/alias/other/${PRIMARY_REPO_NAME}/AGENTS.md`, nonGitDir),
      true,
    ],
    [
      'isProtectedScope fallback (empty cwd): derives repo dir name from scriptRepo',
      () => isProtectedScope(`/alias/scripts/${PRIMARY_REPO_NAME}/probe-draft.md`, ''),
      false,
    ],
    [
      'isProtectedScope fallback (gitRoot): derives marker from gitRoot(cwd) directory name',
      () => isProtectedScope('/alias/docs/custom-checkout/probe-draft.md', customRepoDir),
      false,
    ],
    [
      'isProtectedScope fallback (gitRoot): protected subdir under gitRoot directory name is caught',
      () => isProtectedScope('/alias/other/custom-checkout/scripts/ops/probe.mjs', customRepoDir),
      true,
    ],
    [
      'isProtectedScope fallback (gitRoot): unrelated directory name does not strip ancestor docs/',
      () => isProtectedScope('/alias/docs/unrelated-checkout/probe-draft.md', customRepoDir),
      true,
    ],
  ]

  for (const [name, fn, expected] of scopeCases) {
    total += 1
    const actual = fn()
    const ok = actual === expected
    if (!ok) failed += 1
    console.log(`${ok ? 'ok  ' : 'FAIL'}  ${name}: ${actual}`)
  }

  // --- isolated primary + linked worktree fixture (runs identically inside CI or a worktree) ---
  const isoPrimary = join(fallbackTmp, 'iso-primary')
  const isoWt = join(isoPrimary, '.worktrees', 'task-a')
  mkdirSync(isoPrimary)
  execFileSync('git', ['init', '-b', 'main', '-q'], { cwd: isoPrimary, encoding: 'utf8' })
  execFileSync('git', ['config', 'user.name', 'Test'], { cwd: isoPrimary, encoding: 'utf8' })
  execFileSync('git', ['config', 'user.email', 'test@example.com'], { cwd: isoPrimary, encoding: 'utf8' })
  writeFileSync(join(isoPrimary, 'README.md'), 'init\n')
  execFileSync('git', ['add', 'README.md'], { cwd: isoPrimary, encoding: 'utf8' })
  execFileSync('git', ['commit', '-m', 'init'], { cwd: isoPrimary, encoding: 'utf8' })
  mkdirSync(join(isoPrimary, '.worktrees'))
  execFileSync('git', ['worktree', 'add', '-b', 'feat/task-a', isoWt, 'main'], { cwd: isoPrimary, encoding: 'utf8' })

  const tmpHostedPrimary = join(fallbackTmp, 'tmp', 'iso-primary-under-tmp')
  mkdirSync(tmpHostedPrimary, { recursive: true })
  execFileSync('git', ['init', '-b', 'main', '-q'], { cwd: tmpHostedPrimary, encoding: 'utf8' })
  execFileSync('git', ['config', 'user.name', 'Test'], { cwd: tmpHostedPrimary, encoding: 'utf8' })
  execFileSync('git', ['config', 'user.email', 'test@example.com'], { cwd: tmpHostedPrimary, encoding: 'utf8' })
  writeFileSync(join(tmpHostedPrimary, 'README.md'), 'init\n')
  execFileSync('git', ['add', 'README.md'], { cwd: tmpHostedPrimary, encoding: 'utf8' })
  execFileSync('git', ['commit', '-m', 'init'], { cwd: tmpHostedPrimary, encoding: 'utf8' })

  const isoCases = [
    ['isolated primary under /tmp segment: tracked file write is refused', () => write('README.md', tmpHostedPrimary), 'deny'],
    ['isolated primary under /tmp segment: ln into .agents/rules is refused', () => bash('ln -s /tmp/x .agents/rules/probe', tmpHostedPrimary), 'deny'],
    ['isolated primary under /tmp segment: repo-relative tmp file stays allowed', () => write('tmp/scratch.txt', tmpHostedPrimary), 'allow'],
    ['isolated primary under /tmp segment: repo-relative log file stays allowed', () => write('debug.log', tmpHostedPrimary), 'allow'],
    ['isolated primary: git commit is refused', () => bash('git commit -m "bad"', isoPrimary), 'deny'],
    ['isolated primary: compact -C primary git commit is refused', () => bash(`git -C${isoPrimary} commit -m "bad"`, isoWt), 'deny'],
    ['isolated primary: --git-dir primary git commit is refused', () => bash(`git --git-dir=${isoPrimary}/.git --work-tree=${isoPrimary} commit -m "bad"`, isoWt), 'deny'],
    ['isolated primary: cd ../.. && git commit from worktree is refused', () => bash('cd ../.. && git commit -m "bad"', isoWt), 'deny'],
    ['isolated primary: cd ../.. && git merge feat from worktree is refused', () => bash('cd ../.. && git merge feat/task-a', isoWt), 'deny'],
    ['isolated primary: cd ../.. && git push origin HEAD from worktree is refused', () => bash('cd ../.. && git push origin HEAD', isoWt), 'deny'],
    ['isolated primary: cd .worktrees/task-a && git commit is allowed', () => bash('cd .worktrees/task-a && git commit -m "ok"', isoPrimary), 'allow'],
    ['isolated primary: cd .worktrees/task-a && git push -u origin HEAD is allowed', () => bash('cd .worktrees/task-a && git push -u origin HEAD', isoPrimary), 'allow'],
    ['isolated worktree: env-prefixed nested bash -c push main is refused', () => bash('FOO=1 bash -c "git push origin main"', isoWt), 'deny'],
    ['isolated primary: ln into .agents/rules is refused', () => bash('ln -s /tmp/x .agents/rules/probe', isoPrimary), 'deny'],
    ['isolated primary: git merge feature branch is refused', () => bash('git merge feat/task-a', isoPrimary), 'deny'],
    ['isolated primary: git merge origin/main without --ff-only is refused', () => bash('git merge origin/main', isoPrimary), 'deny'],
    ['isolated primary: git merge --ff-only origin/main is allowed', () => bash('git merge --ff-only origin/main', isoPrimary), 'allow'],
    ['isolated primary: git merge --ff-only origin/main >/dev/null is allowed', () => bash('git merge --ff-only origin/main >/dev/null', isoPrimary), 'allow'],
    ['isolated primary: git merge --ff-only origin/main 2>&1 is allowed', () => bash('git merge --ff-only origin/main 2>&1', isoPrimary), 'allow'],
    ['isolated primary: git pull --ff-only origin main is allowed', () => bash('git pull --ff-only origin main', isoPrimary), 'allow'],
    ['isolated primary: bare git push on main is refused', () => bash('git push', isoPrimary), 'deny'],
    ['isolated primary: git push >/dev/null on main is refused', () => bash('git push >/dev/null', isoPrimary), 'deny'],
    ['isolated primary: git push origin HEAD on main is refused', () => bash('git push origin HEAD', isoPrimary), 'deny'],
    ['isolated worktree: git commit with > in message stays allowed', () => bash('git commit -m "fix: a > b"', isoWt), 'allow'],
    ['isolated worktree: nested bash -c push main is refused', () => bash('bash -c "git push origin main"', isoWt), 'deny'],
    ['isolated worktree: git commit --no-verify is refused', () => bash('git commit --no-verify -m "x"', isoWt), 'deny'],
    ['isolated worktree: git commit -n is refused', () => bash('git commit -n -m "x"', isoWt), 'deny'],
    ['isolated worktree: git commit -anm is refused', () => bash('git commit -anm "x"', isoWt), 'deny'],
    ['isolated worktree: git commit -am followed by -n is refused', () => bash('git commit -am "x" -n', isoWt), 'deny'],
    ['isolated worktree: git -c core.hooksPath override is refused', () => bash('git -c core.hooksPath=/dev/null commit -m "x"', isoWt), 'deny'],
    ['isolated worktree: compact -ccore.hooksPath override is refused', () => bash('git -ccore.hooksPath=/dev/null status', isoWt), 'deny'],
    ['isolated worktree: GIT_CONFIG_PARAMETERS core.hooksPath override is refused', () => bash(`GIT_CONFIG_PARAMETERS="'core.hooksPath=/dev/null'" git commit -m "x"`, isoWt), 'deny'],
    ['isolated worktree: GIT_CONFIG_KEY_0 core.hooksPath override is refused', () => bash('GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null git commit -m "x"', isoWt), 'deny'],
    ['isolated worktree: git config core.hooksPath mutation is refused', () => bash('git config core.hooksPath /dev/null', isoWt), 'deny'],
    ['isolated worktree: git config --unset core.hooksPath is refused', () => bash('git config --unset core.hooksPath', isoWt), 'deny'],
    ['isolated worktree: git config unset --value core.hooksPath is refused', () => bash('git config unset --value /dev/null core.hooksPath', isoWt), 'deny'],
    ['isolated worktree: git config set --value core.hooksPath is refused', () => bash('git config set --value ".*" core.hooksPath /dev/null', isoWt), 'deny'],
    ['isolated worktree: git config set -t path core.hooksPath is refused', () => bash('git config set -t path core.hooksPath /dev/null', isoWt), 'deny'],
    ['isolated worktree: git config --remove-section core is refused', () => bash('git config --remove-section core', isoWt), 'deny'],
    ['isolated worktree: git config --rename-section core core2 is refused', () => bash('git config --rename-section core core2', isoWt), 'deny'],
    ['isolated worktree: git config remove-section core is refused', () => bash('git config remove-section core', isoWt), 'deny'],
    ['isolated worktree: git config rename-section core core2 is refused', () => bash('git config rename-section core core2', isoWt), 'deny'],
    ['isolated worktree: abbreviated --no-veri is refused', () => bash('git commit --no-veri -m "x"', isoWt), 'deny'],
    ['isolated worktree: abbreviated --no-verif is refused', () => bash('git commit --no-verif -m "x"', isoWt), 'deny'],
    ['isolated worktree: env -u before GIT_CONFIG_KEY_0 override is refused', () => bash('env -u FOO GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null git status', isoWt), 'deny'],
    ['isolated worktree: /usr/bin/env git commit --no-verify is refused', () => bash('/usr/bin/env git commit --no-verify -m "msg"', isoWt), 'deny'],
    ['isolated worktree: /usr/bin/env GIT_CONFIG_KEY_0 override is refused', () => bash('/usr/bin/env GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null git status', isoWt), 'deny'],
    ['isolated worktree: /usr/bin/env -u FOO GIT_CONFIG_KEY_0 override is refused', () => bash('/usr/bin/env -u FOO GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null git status', isoWt), 'deny'],
    ['isolated worktree: env -S git commit --no-verify is refused', () => bash('env -S "git commit --no-verify -m msg"', isoWt), 'deny'],
    ['isolated worktree: attached env -S"..." git commit --no-verify is refused', () => bash('env -S"git commit --no-verify -m x"', isoWt), 'deny'],
    ['isolated worktree: attached env -S"..." git commit -n is refused', () => bash('env -S"git commit -n -m x"', isoWt), 'deny'],
    ['isolated worktree: combined env -iS git commit --no-verify is refused', () => bash('env -iS "git commit --no-verify -m x"', isoWt), 'deny'],
    ['isolated worktree: combined env -vS git commit --no-verify is refused', () => bash('env -vS "git commit --no-verify -m x"', isoWt), 'deny'],
    ['isolated worktree: chained env -u FOO env -S git commit --no-verify is refused', () => bash('env -u FOO env -S "git commit --no-verify -m x"', isoWt), 'deny'],
    ['isolated worktree: env -uS git commit --no-verify is refused', () => bash('env -uS git commit --no-verify -m x', isoWt), 'deny'],
    ['isolated worktree: env -uAWS git commit --no-verify is refused', () => bash('env -uAWS git commit --no-verify -m x', isoWt), 'deny'],
    ['isolated worktree: env -CS git commit --no-verify is refused', () => bash('env -CS git commit --no-verify -m x', isoWt), 'deny'],
    ['isolated worktree: env -uS git -c core.hooksPath override is refused', () => bash('env -uS git -c core.hooksPath=/dev/null status', isoWt), 'deny'],
    ['isolated worktree: env -i -uS git commit -n is refused', () => bash('env -i -uS git commit -n -m x', isoWt), 'deny'],
    ['isolated worktree: command env -uS git commit --no-verify is refused', () => bash('command env -uS git commit --no-verify -m x', isoWt), 'deny'],
    ['isolated worktree: env -S split before --no-verify is refused', () => bash('env -S"git commit" --no-verify -m x', isoWt), 'deny'],
    ['isolated worktree: env -S split before core.hooksPath is refused', () => bash('env -S"git -c" core.hooksPath=/dev/null status', isoWt), 'deny'],
    ['isolated worktree: env --split-string split before --no-verify is refused', () => bash('env --split-string="git commit" --no-verify -m x', isoWt), 'deny'],
    ['isolated worktree: env -iS split before --no-verify is refused', () => bash('env -iS"git commit" --no-verify -m x', isoWt), 'deny'],
    ['isolated worktree: env -P /usr/bin git commit --no-verify is refused', () => bash('env -P /usr/bin git commit --no-verify -m x', isoWt), 'deny'],
    ['isolated worktree: env -i -P /usr/bin core.hooksPath override is refused', () => bash('env -i -P /usr/bin git -c core.hooksPath=/dev/null status', isoWt), 'deny'],
    ['isolated worktree: env -P /usr/bin GIT_CONFIG_KEY_0 override is refused', () => bash('env -P /usr/bin GIT_CONFIG_KEY_0=core.hooksPath git status', isoWt), 'deny'],
    ['isolated worktree: env -PS git commit --no-verify is refused', () => bash('env -PS git commit --no-verify -m x', isoWt), 'deny'],
    ['isolated worktree: env --argv0 foo git commit --no-verify is refused', () => bash('env --argv0 foo git commit --no-verify -m x', isoWt), 'deny'],
    ['isolated worktree: env -a foo git commit --no-verify is refused', () => bash('env -a foo git commit --no-verify -m x', isoWt), 'deny'],
    ['isolated worktree: env -C primary git commit is refused', () => bash(`env -C ${isoPrimary} git commit -m x`, isoWt), 'deny'],
    ['isolated worktree: env -C primary bash -c git commit is refused', () => bash(`env -C ${isoPrimary} bash -c "git commit -m x"`, isoWt), 'deny'],
    ['isolated worktree: env -C primary sh -c git commit is refused', () => bash(`env -C ${isoPrimary} sh -c "git commit -m x"`, isoWt), 'deny'],
    ['isolated worktree: env -S "-i git commit --no-verify" is refused', () => bash('env -S "-i git commit --no-verify -m x"', isoWt), 'deny'],
    ['isolated worktree: env -S "-u FOO git commit --no-verify" is refused', () => bash('env -S "-u FOO git commit --no-verify -m x"', isoWt), 'deny'],
    ['isolated worktree: env -S "-C primary git commit" is refused', () => bash(`env -S "-C ${isoPrimary} git commit -m x"`, isoWt), 'deny'],
    ['isolated worktree: env -S "-i" -C primary git commit is refused', () => bash(`env -S "-i" -C ${isoPrimary} git commit -m x`, isoWt), 'deny'],
    ['isolated worktree: env -S "-S git commit --no-verify" is refused', () => bash('env -S "-S \\"git commit --no-verify -m x\\""', isoWt), 'deny'],
    ['isolated worktree: env -S "-i echo ok" stays allowed', () => bash('env -S "-i echo ok"', isoWt), 'allow'],
    [
      'isolated worktree: 8-level nested env -S fails closed',
      () => {
        let nested = 'git commit --no-verify -m x'
        for (let k = 0; k < 8; k += 1) {
          nested = `env -S "${nested.replaceAll('\\', '\\\\').replaceAll('"', '\\"')}"`
        }
        return bash(nested, isoWt)
      },
      'deny',
    ],
    ['isolated worktree: env -uS echo ok stays allowed', () => bash('env -uS echo ok', isoWt), 'allow'],
    ['isolated worktree: echo mentioning env -S stays allowed', () => bash('echo env -S "git commit --no-verify -m x"', isoWt), 'allow'],
    ['isolated worktree: env --split-string hooksPath override is refused', () => bash('env --split-string="git -c core.hooksPath=/dev/null status"', isoWt), 'deny'],
    ['isolated worktree: GIT_CONFIG_PARAMETERS before bash -c is refused', () => bash(`GIT_CONFIG_PARAMETERS="'core.hooksPath=/dev/null'" bash -c "git commit -m x"`, isoWt), 'deny'],
    ['isolated worktree: GIT_CONFIG_KEY_0 before bash -c is refused', () => bash('GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null bash -c "git commit -m x"', isoWt), 'deny'],
    ['isolated worktree: env GIT_CONFIG_PARAMETERS before sh -c is refused', () => bash(`env GIT_CONFIG_PARAMETERS="'core.hooksPath=/dev/null'" sh -c "git commit -m x"`, isoWt), 'deny'],
    ['isolated worktree: GIT_CONFIG_PARAMETERS before env -S is refused', () => bash(`GIT_CONFIG_PARAMETERS="'core.hooksPath=/dev/null'" env -S "git commit -m x"`, isoWt), 'deny'],
    ['isolated worktree: declare -x GIT_CONFIG_PARAMETERS is refused', () => bash(`declare -x GIT_CONFIG_PARAMETERS="'core.hooksPath=/dev/null'" && git commit -m x`, isoWt), 'deny'],
    ['isolated worktree: typeset -x GIT_CONFIG_KEY_0 is refused', () => bash('typeset -x GIT_CONFIG_KEY_0=core.hooksPath && git commit -m x', isoWt), 'deny'],
    ['isolated worktree: command git -c core.hooksPath override is refused', () => bash('command git -c core.hooksPath=/dev/null status', isoWt), 'deny'],
    ['isolated worktree: exec git -c core.hooksPath override is refused', () => bash('exec git -c core.hooksPath=/dev/null status', isoWt), 'deny'],
    ['isolated worktree: export GIT_CONFIG_PARAMETERS override is refused', () => bash(`export GIT_CONFIG_PARAMETERS="'core.hooksPath=/dev/null'" && git status`, isoWt), 'deny'],
    ['isolated worktree: GPG -Skeyname containing n stays allowed', () => bash('git commit -Skeyname -m "signed"', isoWt), 'allow'],
    ['isolated worktree: -uno stays allowed', () => bash('git commit -uno -m "msg"', isoWt), 'allow'],
    ['isolated worktree: -unormal stays allowed', () => bash('git commit -unormal -m "msg"', isoWt), 'allow'],
    ['isolated worktree: nested bash -c commit --no-verify is refused', () => bash('bash -c "git commit --no-verify -m x"', isoWt), 'deny'],
    ['isolated worktree: commit message mentioning -n stays allowed', () => bash('git commit -m "fix: handle -n flag"', isoWt), 'allow'],
    ['isolated worktree: compact -m"-n" stays allowed', () => bash('git commit -m"-n"', isoWt), 'allow'],
    ['isolated worktree: commit -am mentioning --no-verify stays allowed', () => bash('git commit -am "docs: mention --no-verify"', isoWt), 'allow'],
    ['isolated worktree: commit --amend --no-edit stays allowed', () => bash('git commit --amend --no-edit', isoWt), 'allow'],
    ['isolated worktree: git config --get core.hooksPath stays allowed', () => bash('git config --get core.hooksPath', isoWt), 'allow'],
    ['isolated worktree: git config --list stays allowed', () => bash('git config --list', isoWt), 'allow'],
  ]
  for (const [name, fn, expected] of isoCases) {
    total += 1
    const result = fn()
    const decision = result.permissionDecision
    const ok = decision === expected
    if (!ok) failed += 1
    const reason = decision === 'deny' ? ` — ${String(result.permissionDecisionReason).split('\n')[0].slice(0, 60)}` : ''
    console.log(`${ok ? 'ok  ' : 'FAIL'}  ${name}: ${decision}${reason}`)
  }

  // Read-only git probes in guard-worktree must always pass --no-optional-locks and GIT_OPTIONAL_LOCKS=0
  total += 1
  const realGit = spawnSync('which', ['git'], { encoding: 'utf8' }).stdout.trim()
  const spyBin = join(fallbackTmp, 'spy-bin')
  const spyLog = join(fallbackTmp, 'git-calls.log')
  mkdirSync(spyBin, { recursive: true })
  writeFileSync(
    join(spyBin, 'git'),
    `#!/bin/sh\nprintf '%s|%s\\n' "\${GIT_OPTIONAL_LOCKS:-UNSET}" "$*" >> "${spyLog}"\nexec "${realGit}" "$@"\n`,
    { mode: 0o755 },
  )
  const spyRes = spawnSync(process.execPath, [guard], {
    cwd: isoPrimary,
    env: { ...process.env, PATH: `${spyBin}:${process.env.PATH || ''}` },
    input: JSON.stringify({
      hook_event_name: 'PreToolUse',
      tool_name: 'write',
      cwd: isoPrimary,
      tool_input: { file_path: join(isoPrimary, 'README.md') },
    }),
    encoding: 'utf8',
  })
  const spyLines = existsSync(spyLog) ? readFileSync(spyLog, 'utf8').trim().split('\n').filter(Boolean) : []
  const spyOk =
    spyRes.status === 0 &&
    spyLines.length > 0 &&
    spyLines.every((line) => {
      const [optLocks, argv] = line.split('|')
      return optLocks === '0' && argv.startsWith('--no-optional-locks ')
    }) &&
    !existsSync(join(isoPrimary, '.git/index.lock'))
  if (!spyOk) failed += 1
  console.log(`${spyOk ? 'ok  ' : 'FAIL'}  read-only guard probes always pass --no-optional-locks and GIT_OPTIONAL_LOCKS=0 (${spyLines.length} calls)`)

  // Antigravity toolCall protojson protocol cases
  const runAgy = (name, args, cwd = isoPrimary) => {
    const payload = JSON.stringify({
      hookEventName: 'PreToolUse',
      cwd,
      toolCall: { name, args },
    })
    const res = spawnSync(process.execPath, [guard], { input: payload, encoding: 'utf8' })
    if (res.status !== 0) throw new Error(`antigravity guard exited ${res.status}: ${res.stderr}`)
    return JSON.parse(res.stdout)
  }

  const agyCases = [
    ['antigravity write_file on primary tracked file is refused', () => runAgy('write_file', { Path: join(isoPrimary, 'README.md') }), 'deny'],
    ['antigravity edit_file on primary tracked file is refused', () => runAgy('edit_file', { Path: join(isoPrimary, 'README.md') }), 'deny'],
    ['antigravity run_command git push origin main is refused', () => runAgy('run_command', { CommandLine: 'git push origin main' }, isoWt), 'deny'],
    ['antigravity run_command git commit --no-verify is refused', () => runAgy('run_command', { CommandLine: 'git commit --no-verify -m "x"' }, isoWt), 'deny'],
    ['antigravity write_file inside linked worktree is allowed', () => runAgy('write_file', { Path: join(isoWt, 'README.md') }, isoWt), 'allow'],
  ]
  for (const [name, fn, expected] of agyCases) {
    total += 1
    const res = fn()
    const ok = res.decision === expected && !('hookSpecificOutput' in res) && (expected !== 'deny' || typeof res.reason === 'string')
    if (!ok) failed += 1
    console.log(`${ok ? 'ok  ' : 'FAIL'}  ${name}: ${res.decision}`)
  }
} finally {
  rmSync(fallbackTmp, { recursive: true, force: true })
}

console.log(`\n${total - failed}/${total} passed`)
process.exit(failed === 0 ? 0 : 1)
