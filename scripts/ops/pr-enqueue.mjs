#!/usr/bin/env node
/**
 * scripts/ops/pr-enqueue.mjs
 *
 * SHA-bound Merge Queue enqueuer and monitor for omnimux-gateway.
 * Enforces:
 *   1. Clean linked worktree under .worktrees/ matching the expected HEAD SHA
 *   2. Conflict-free `git merge-tree --write-tree origin/main <headSha>` (BEHIND allowed, DIRTY refused)
 *   3. Remote PR state + public-boundary / Agent PR body validation
 *   4. Independent review APPROVE/PASS explicitly bound to exact 40-char headSha
 *   5. All target-branch required checks green on exact headSha (or not yet failed in --auto mode)
 *   6. Atomic GraphQL `enqueuePullRequest(expectedHeadOid)` or `enablePullRequestAutoMerge(expectedHeadOid)`
 */

import { spawnSync } from 'node:child_process'
import { existsSync, realpathSync } from 'node:fs'
import { basename, dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { setTimeout as delay } from 'node:timers/promises'
import { checkPublicBoundary, extractSection, validatePrBody } from './check-pr-body.mjs'
import { isTransientGhError, withTransientRetry } from './gh-retry.mjs'
import { evaluatePr, queryPr, waitForPr } from './pr-wait.mjs'
import { readCheckRuns, readRequiredChecks } from './required-pr-checks.mjs'

const DEFAULT_REPO = process.env.OMNIMUX_PR_REPO || 'omnimux-ai/omnimux-gateway'
const DEFAULT_INTERVAL_SECONDS = 20
const DEFAULT_TIMEOUT_SECONDS = 1800
const DEFAULT_MAX_TRANSIENT_ERRORS = 5
const FULL_SHA = /^[a-f0-9]{40}$/i
const CLEAN_STATUS_ERROR_RE = /clean status|already ready|pull request is clean/i

const PR_QUERY = `query($owner:String!,$repo:String!,$number:Int!) {
  repository(owner:$owner,name:$repo) {
    nameWithOwner
    pullRequest(number:$number) {
      id number url body state isDraft isMergeQueueEnabled isInMergeQueue mergeStateStatus
      headRefName headRefOid headRepository { nameWithOwner }
      baseRefName baseRef { target { oid } }
      autoMergeRequest { enabledAt mergeMethod }
      mergeQueueEntry { id position state }
      mergedAt mergeCommit { oid }
      comments(last: 50) { nodes { body author { login } createdAt } }
      reviews(last: 20) { nodes { state body author { login } submittedAt commit { oid } } }
    }
  }
}`

const ENQUEUE_MUTATION = `mutation($id:ID!,$head:GitObjectID!) {
  enqueuePullRequest(input:{pullRequestId:$id,expectedHeadOid:$head}) {
    mergeQueueEntry { id position state }
  }
}`

const ENABLE_AUTO_MERGE_MUTATION = `mutation($id:ID!,$head:GitObjectID!) {
  enablePullRequestAutoMerge(input:{pullRequestId:$id,expectedHeadOid:$head}) {
    pullRequest { number autoMergeRequest { enabledAt mergeMethod } }
  }
}`

export class EnqueueError extends Error {
  constructor(message, code = 1) {
    super(message)
    this.name = 'EnqueueError'
    this.exitCode = code
  }
}

function positiveInteger(value, name) {
  const parsed = Number(value)
  if (!Number.isInteger(parsed) || parsed <= 0) {
    throw new EnqueueError(`${name} must be a positive integer`, 2)
  }
  return parsed
}

export function parseArgs(argv) {
  const options = {
    pr: '',
    head: '',
    repo: DEFAULT_REPO,
    auto: false,
    wait: false,
    waitChecks: false,
    intervalMs: DEFAULT_INTERVAL_SECONDS * 1000,
    timeoutMs: DEFAULT_TIMEOUT_SECONDS * 1000,
    skipBodyCheck: false,
    dryRun: false,
    json: false,
  }
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i]
    const next = () => {
      if (argv[i + 1] === undefined || argv[i + 1].startsWith('--')) {
        throw new EnqueueError(`missing value for ${arg}`, 2)
      }
      i += 1
      return argv[i]
    }
    if (arg === '--pr') options.pr = String(positiveInteger(next(), '--pr'))
    else if (arg === '--head') {
      options.head = next().toLowerCase()
      if (!FULL_SHA.test(options.head)) {
        throw new EnqueueError('--head must be a full 40-character commit SHA', 2)
      }
    } else if (arg === '--repo') options.repo = next()
    else if (arg === '--auto') options.auto = true
    else if (arg === '--wait') options.wait = true
    else if (arg === '--wait-checks') options.waitChecks = true
    else if (arg === '--interval') options.intervalMs = positiveInteger(next(), '--interval') * 1000
    else if (arg === '--timeout') options.timeoutMs = positiveInteger(next(), '--timeout') * 1000
    else if (arg === '--skip-body-check') options.skipBodyCheck = true
    else if (arg === '--dry-run') options.dryRun = true
    else if (arg === '--json') options.json = true
    else throw new EnqueueError(`unknown argument: ${arg}`, 2)
  }
  if (!options.pr) throw new EnqueueError('--pr is required', 2)
  if (options.auto && options.waitChecks) {
    throw new EnqueueError('--wait-checks cannot be combined with --auto', 2)
  }
  return options
}

function execProgram(run, cwd, program, args, extraOpts = {}) {
  const res = run(program, args, { cwd, encoding: 'utf8', timeout: 60_000, ...extraOpts })
  if (res.error) throw new EnqueueError(`${program} failed: ${res.error.message}`, 2)
  if (res.status !== 0) {
    const stderr = String(res.stderr || '').trim()
    const stdout = String(res.stdout || '').trim()
    const msg = stderr
      ? `${program} ${args[0]} failed: ${stderr}`
      : `${program} ${args[0]} failed (exit ${res.status})${stdout ? ': see command output' : ''}`
    const error = new EnqueueError(msg, 1)
    error.stderr = stderr
    error.stdout = stdout
    throw error
  }
  return String(res.stdout ?? '')
}

function inspectLocalWorktree(cwd, run, expectedHead) {
  const git = (...args) =>
    execProgram(run, cwd, 'git', ['--no-optional-locks', ...args], {
      env: { ...process.env, GIT_OPTIONAL_LOCKS: '0' },
    }).trim()
  const top = realpathSync(git('rev-parse', '--show-toplevel'))
  const commonGitDir = realpathSync(git('rev-parse', '--path-format=absolute', '--git-common-dir'))
  if (basename(commonGitDir) !== '.git' || dirname(top) !== resolve(dirname(commonGitDir), '.worktrees')) {
    throw new EnqueueError('must run inside a linked worktree under <repo>/.worktrees/')
  }
  const dirty = git('status', '--porcelain', '--untracked-files=normal')
  if (dirty) {
    throw new EnqueueError(`worktree is dirty; commit or clean before enqueueing:\n${dirty}`)
  }
  const branch = git('symbolic-ref', '--short', 'HEAD')
  if (!branch) throw new EnqueueError('worktree is in detached HEAD state')
  const headSha = git('rev-parse', '--verify', 'HEAD^{commit}').toLowerCase()
  if (expectedHead && expectedHead.toLowerCase() !== headSha) {
    throw new EnqueueError(`local HEAD ${headSha} does not match --head ${expectedHead}`)
  }
  return { root: top, branch, headSha }
}

function checkMergeTree(cwd, run, headSha) {
  execProgram(run, cwd, 'git', ['fetch', 'origin', 'main', '--quiet'])
  const res = run('git', ['merge-tree', '--write-tree', 'origin/main', headSha], {
    cwd,
    encoding: 'utf8',
    timeout: 60_000,
  })
  if (res.error) throw new EnqueueError(`git merge-tree failed: ${res.error.message}`, 2)
  const tree = String(res.stdout || '').trim().split(/\r?\n/)[0]?.trim() || ''
  if (res.status !== 0 || !FULL_SHA.test(tree)) {
    throw new EnqueueError('DIRTY: conflicts with origin/main; rebase and re-review before enqueueing')
  }
  return tree.toLowerCase()
}

function checkPrBodyAndBoundary(body) {
  const text = String(body || '')
  const isAgentTemplate = text.includes('## Agent') || text.includes('## Independent review')
  if (isAgentTemplate) {
    const res = validatePrBody(text)
    if (!res.ok) {
      throw new EnqueueError(`PR body failed validation: ${res.failures.join('; ')}`)
    }
    return
  }
  const boundaryFailures = checkPublicBoundary(text)
  if (boundaryFailures.length > 0) {
    throw new EnqueueError(`PR body failed public-boundary check: ${boundaryFailures.join('; ')}`)
  }
}

function extractReviewVerdicts(text) {
  const tokens = []
  const patterns = [
    /(?:^|\n)\s*(?:[-*]\s*)?[`*_]*verdict[`*_]*\s*[:：][`*_]*\s*[`*_]*([A-Za-z_]+)/gim,
    /independent(?:\s+pr)?\s+review[`*_]*\s*[:：][`*_]*\s*[`*_]*([A-Za-z_]+)/gim,
    /independent(?:\s+pr)?\s+review\s+[`*_]*(PASS|APPROVE|APPROVED|BLOCK|FAIL|REJECT)\b/gim,
  ]
  for (const pattern of patterns) {
    for (const match of String(text || '').matchAll(pattern)) {
      tokens.push(match[1].toUpperCase())
    }
  }
  return tokens
}

/**
 * Verify that PR body or PR comments/reviews contain an explicit PASS/APPROVE
 * independent review bound to the exact 40-char headSha, with no later BLOCK on
 * that same SHA.
 */
export function verifyIndependentReview(pr, headSha) {
  const targetSha = String(headSha || '').toLowerCase()
  if (!FULL_SHA.test(targetSha)) {
    return { ok: false, reason: 'missing valid 40-character headSha' }
  }

  const body = String(pr?.body || '')
  const section = extractSection(body, '## Independent review')
  const bodyHasSha = section.toLowerCase().includes(targetSha)
  const bodyTokens = extractReviewVerdicts(section)
  const bodyRejected = bodyHasSha && bodyTokens.some((tok) => ['BLOCK', 'REJECT', 'FAIL', 'CHANGES_REQUESTED'].includes(tok))
  const bodyApproved =
    bodyHasSha && !bodyRejected && bodyTokens.some((tok) => tok === 'APPROVE' || tok === 'APPROVED' || tok === 'PASS')

  const timelineEvents = []
  let seq = 0
  const comments = Array.isArray(pr?.comments?.nodes) ? pr.comments.nodes : Array.isArray(pr?.comments) ? pr.comments : []
  for (const comment of comments) {
    timelineEvents.push({
      kind: 'comment',
      body: String(comment?.body || ''),
      commitOid: '',
      state: '',
      author: comment?.author?.login || '',
      createdAt: comment?.createdAt || '',
      seq: seq++,
    })
  }
  const reviews = Array.isArray(pr?.reviews?.nodes) ? pr.reviews.nodes : Array.isArray(pr?.reviews) ? pr.reviews : []
  for (const review of reviews) {
    timelineEvents.push({
      kind: 'review',
      body: String(review?.body || ''),
      commitOid: String(review?.commit?.oid || '').toLowerCase(),
      state: String(review?.state || '').toUpperCase(),
      author: review?.author?.login || '',
      createdAt: review?.submittedAt || '',
      seq: seq++,
    })
  }

  timelineEvents.sort((a, b) => {
    const ta = a.createdAt ? Date.parse(a.createdAt) : Number.NaN
    const tb = b.createdAt ? Date.parse(b.createdAt) : Number.NaN
    if (Number.isFinite(ta) && Number.isFinite(tb) && ta !== tb) return ta - tb
    return a.seq - b.seq
  })

  let commentOrReviewApproved = false
  let blockedAfterApproval = false
  for (const event of timelineEvents) {
    const text = event.body
    const lower = text.toLowerCase()
    const matchesSha = lower.includes(targetSha) || (event.kind === 'review' && event.commitOid === targetSha)
    if (!matchesSha) continue

    const explicitTokens = extractReviewVerdicts(text)
    const explicitBlock =
      event.state === 'CHANGES_REQUESTED' ||
      explicitTokens.some((tok) => ['BLOCK', 'FAIL', 'REJECT', 'CHANGES_REQUESTED'].includes(tok))
    if (explicitBlock) {
      blockedAfterApproval = true
      commentOrReviewApproved = false
      continue
    }

    const explicitPass =
      (event.kind === 'review' && event.state === 'APPROVED' && event.commitOid === targetSha) ||
      explicitTokens.some((tok) => tok === 'PASS' || tok === 'APPROVE' || tok === 'APPROVED')
    if (explicitPass) {
      commentOrReviewApproved = true
      blockedAfterApproval = false
    }
  }

  if (blockedAfterApproval || bodyRejected) {
    return { ok: false, reason: `independent review for ${targetSha} is blocked/rejected` }
  }
  if (bodyApproved || commentOrReviewApproved) {
    return {
      ok: true,
      source: bodyApproved ? 'pr-body' : 'pr-comment-or-review',
      headSha: targetSha,
    }
  }
  return {
    ok: false,
    reason: `missing independent review PASS/APPROVE bound to exact head SHA ${targetSha}`,
  }
}

function createGraphqlClient(cwd, run, repo, sleep = delay) {
  const [owner, name] = repo.split('/')
  if (!owner || !name) throw new EnqueueError(`invalid --repo "${repo}"; expected owner/name`, 2)

  async function graphql(query, bindings, retryOptions = {}) {
    return withTransientRetry(
      () => {
        const out = execProgram(run, cwd, 'gh', ['api', 'graphql', '-f', `query=${query}`, ...bindings])
        const parsed = JSON.parse(out)
        if (Array.isArray(parsed.errors) && parsed.errors.length > 0) {
          throw new EnqueueError(`GitHub GraphQL error: ${parsed.errors.map((e) => e.message).join('; ')}`)
        }
        return parsed.data
      },
      { sleep, ...retryOptions },
    )
  }

  return {
    async readPr(number, retryOptions = {}) {
      const data = await graphql(
        PR_QUERY,
        ['-f', `owner=${owner}`, '-f', `repo=${name}`, '-F', `number=${number}`],
        retryOptions,
      )
      const repository = data?.repository
      const pr = repository?.pullRequest
      if (!pr || !pr.id || repository?.nameWithOwner?.toLowerCase() !== repo.toLowerCase()) {
        throw new EnqueueError(`cannot resolve PR #${number} in ${repo}`)
      }
      return pr
    },
    async enqueue(pullRequestId, headSha) {
      // Write mutations stay single-attempt to avoid duplicate/conflicting queue writes on lost replies.
      const data = await graphql(ENQUEUE_MUTATION, ['-f', `id=${pullRequestId}`, '-f', `head=${headSha}`], { maxAttempts: 1 })
      return data?.enqueuePullRequest?.mergeQueueEntry || null
    },
    async enableAutoMerge(pullRequestId, headSha) {
      const data = await graphql(ENABLE_AUTO_MERGE_MUTATION, ['-f', `id=${pullRequestId}`, '-f', `head=${headSha}`], { maxAttempts: 1 })
      return data?.enablePullRequestAutoMerge?.pullRequest?.autoMergeRequest || null
    },
  }
}

async function readChecksVerdict(options, headSha, deps, sleep, retryOptions = {}) {
  const prSnapshot = await withTransientRetry(
    () => (deps.queryPr || queryPr)(options.pr, options.repo),
    { sleep, ...retryOptions },
  )
  const configured = deps.readRequiredChecks
    ? await deps.readRequiredChecks(options.repo, 'main')
    : await readRequiredChecks(options.repo, 'main', undefined, { sleep, ...retryOptions })
  if (!Array.isArray(configured) || configured.length === 0) {
    throw new EnqueueError(`no configured required checks found for ${options.repo}:main`)
  }
  const requiredChecks = configured.filter((rule) => rule.appId === null).map((rule) => rule.name)
  const requiredSources = configured.filter((rule) => rule.appId !== null)
  const checkRuns = requiredSources.length
    ? deps.readCheckRuns
      ? await deps.readCheckRuns(options.repo, headSha)
      : await readCheckRuns(options.repo, headSha, undefined, { sleep, ...retryOptions })
    : []
  return evaluatePr(prSnapshot, 'checks', {
    head: headSha,
    base: 'main',
    requiredChecks,
    requiredSources,
    checkRuns,
  })
}

async function verifyOrWaitRequiredChecks(options, headSha, deps, sleep) {
  if (options.waitChecks) {
    const waited = await (deps.waitForPr || waitForPr)(
      {
        pr: String(options.pr),
        until: 'checks',
        repo: options.repo,
        head: headSha,
        required: true,
        requiredChecks: [],
        intervalMs: options.intervalMs,
        timeoutMs: options.timeoutMs,
      },
      {
        query: deps.queryPr,
        requiredChecks: deps.readRequiredChecks,
        checkRuns: deps.readCheckRuns,
        sleep: deps.sleep,
        now: deps.now,
      },
    )
    if (!waited.ok) {
      throw new EnqueueError(`required checks failed: ${waited.reason}`, waited.status === 'timeout' ? 2 : 1)
    }
    return waited.checks
  }

  const verdict = await readChecksVerdict(options, headSha, deps, sleep)
  if (verdict.status !== 'pass') {
    throw new EnqueueError(`required checks not ready: ${verdict.reason}`)
  }
  return verdict.checks
}

function assertPrMatchesCandidate(pr, local, repo) {
  if (pr.state !== 'OPEN') throw new EnqueueError(`PR #${pr.number} state is ${pr.state}, expected OPEN`)
  if (pr.isDraft) throw new EnqueueError(`PR #${pr.number} is still a draft`)
  if (pr.baseRefName !== 'main') throw new EnqueueError(`PR #${pr.number} targets ${pr.baseRefName}, expected main`)
  if (pr.headRefName !== local.branch) {
    throw new EnqueueError(`PR #${pr.number} head branch ${pr.headRefName} does not match local ${local.branch}`)
  }
  if (String(pr.headRefOid || '').toLowerCase() !== local.headSha) {
    throw new EnqueueError(`PR #${pr.number} head ${pr.headRefOid} does not match local ${local.headSha}`)
  }
  if (pr.headRepository?.nameWithOwner?.toLowerCase() !== repo.toLowerCase()) {
    throw new EnqueueError(`PR #${pr.number} head repository is external/fork; refusing auto-enqueue`)
  }
  if (pr.isMergeQueueEnabled !== true) {
    throw new EnqueueError(`Merge Queue is not enabled on ${repo}:${pr.baseRefName}`)
  }
}

export async function enqueueReviewedPr(options, deps = {}) {
  const cwd = deps.cwd || process.cwd()
  const run = deps.run || spawnSync
  const now = deps.now || Date.now
  const sleep = deps.sleep || delay

  const local = deps.inspectLocalWorktree
    ? deps.inspectLocalWorktree(cwd, options.head)
    : inspectLocalWorktree(cwd, run, options.head)
  const mergeTree = deps.checkMergeTree
    ? deps.checkMergeTree(cwd, local.headSha)
    : checkMergeTree(cwd, run, local.headSha)

  const remote = deps.remote || createGraphqlClient(cwd, run, options.repo, sleep)
  let pr = await remote.readPr(Number(options.pr))

  if (
    pr.state === 'MERGED' &&
    String(pr.headRefOid || '').toLowerCase() === local.headSha &&
    pr.mergedAt &&
    FULL_SHA.test(pr.mergeCommit?.oid || '')
  ) {
    return {
      ok: true,
      status: 'merged',
      pr: pr.number,
      url: pr.url,
      headSha: local.headSha,
      mergeTree,
      mergeCommit: pr.mergeCommit.oid.toLowerCase(),
      mergedAt: pr.mergedAt,
    }
  }

  assertPrMatchesCandidate(pr, local, options.repo)
  if (!options.skipBodyCheck) checkPrBodyAndBoundary(pr.body)

  const review = verifyIndependentReview(pr, local.headSha)
  if (!review.ok) throw new EnqueueError(review.reason)

  let queueEntry = pr.isInMergeQueue && pr.mergeQueueEntry?.id ? pr.mergeQueueEntry : null
  let autoMergeEnabledAt = pr.autoMergeRequest?.enabledAt || null
  let checksCount = 0

  if (options.auto) {
    const verdict = await readChecksVerdict(options, local.headSha, deps, sleep)
    if (verdict.status === 'fail') {
      throw new EnqueueError(`required checks failed: ${verdict.reason}`)
    }
    checksCount = verdict.checks.total

    if (options.dryRun) {
      return {
        ok: true,
        status: 'dry-run',
        mode: 'auto',
        pr: pr.number,
        url: pr.url,
        headSha: local.headSha,
        mergeTree,
        reviewSource: review.source,
        checksReady: verdict.status === 'pass',
        checksCount,
      }
    }

    if (!queueEntry) {
      if (verdict.status === 'pass') {
        queueEntry = await remote.enqueue(pr.id, local.headSha)
        if (!queueEntry?.id) {
          throw new EnqueueError('GitHub enqueuePullRequest returned no mergeQueueEntry')
        }
      } else if (!autoMergeEnabledAt) {
        try {
          const autoResult = await remote.enableAutoMerge(pr.id, local.headSha)
          autoMergeEnabledAt = autoResult?.enabledAt || new Date(now()).toISOString()
        } catch (error) {
          if (CLEAN_STATUS_ERROR_RE.test(String(error?.message || error))) {
            queueEntry = await remote.enqueue(pr.id, local.headSha)
            if (!queueEntry?.id) {
              throw new EnqueueError('GitHub enqueuePullRequest returned no mergeQueueEntry')
            }
          } else {
            throw error
          }
        }
      }
    }

    if (!options.wait) {
      return {
        ok: true,
        status: queueEntry ? 'enqueued' : 'auto-merge-enabled',
        pr: pr.number,
        url: pr.url,
        headSha: local.headSha,
        mergeTree,
        reviewSource: review.source,
        ...(queueEntry ? { queueId: queueEntry.id } : { autoMergeEnabledAt }),
      }
    }
  } else {
    const checks = await verifyOrWaitRequiredChecks(options, local.headSha, deps, sleep)
    checksCount = checks.total

    if (options.dryRun) {
      return {
        ok: true,
        status: 'dry-run',
        pr: pr.number,
        url: pr.url,
        headSha: local.headSha,
        mergeTree,
        reviewSource: review.source,
        checksCount,
      }
    }

    if (!queueEntry) {
      queueEntry = await remote.enqueue(pr.id, local.headSha)
      if (!queueEntry?.id) {
        throw new EnqueueError('GitHub enqueuePullRequest returned no mergeQueueEntry')
      }
    }

    if (!options.wait) {
      return {
        ok: true,
        status: 'enqueued',
        pr: pr.number,
        url: pr.url,
        headSha: local.headSha,
        mergeTree,
        queueId: queueEntry.id,
        reviewSource: review.source,
      }
    }
  }

  const maxTransientErrors = deps.maxTransientErrors ?? DEFAULT_MAX_TRANSIENT_ERRORS
  const deadline = now() + options.timeoutMs
  let sawInQueue = Boolean(pr.isInMergeQueue)
  let missingQueuePolls = 0
  let missingAutoPolls = 0
  let consecutiveTransientErrors = 0

  if (!sawInQueue && now() < deadline) {
    const initialDelay = queueEntry ? Math.min(5_000, options.intervalMs) : options.intervalMs
    await sleep(Math.min(initialDelay, deadline - now()))
  }
  for (;;) {
    try {
      // Single-layer retry inside the wait loop: outer loop owns backoff & deadline.
      pr = await remote.readPr(Number(options.pr), { maxAttempts: 1 })
    } catch (error) {
      if (!isTransientGhError(error)) throw error
      consecutiveTransientErrors += 1
      if (consecutiveTransientErrors >= maxTransientErrors) throw error
      if (now() >= deadline) {
        const label = queueEntry ? `Merge Queue entry ${queueEntry.id}` : `auto-merge PR #${options.pr}`
        throw new EnqueueError(`timed out waiting for ${label} after transient errors`, 2)
      }
      await sleep(Math.min(options.intervalMs, deadline - now()))
      continue
    }
    if (
      pr.state === 'MERGED' &&
      String(pr.headRefOid || '').toLowerCase() === local.headSha &&
      pr.mergedAt &&
      FULL_SHA.test(pr.mergeCommit?.oid || '')
    ) {
      return {
        ok: true,
        status: 'merged',
        pr: pr.number,
        url: pr.url,
        headSha: local.headSha,
        mergeTree,
        ...(queueEntry ? { queueId: queueEntry.id } : {}),
        ...(autoMergeEnabledAt && !queueEntry ? { autoMergeEnabledAt } : {}),
        mergeCommit: pr.mergeCommit.oid.toLowerCase(),
        mergedAt: pr.mergedAt,
      }
    }
    if (pr.state === 'CLOSED') {
      throw new EnqueueError(`PR #${pr.number} was closed without merging`)
    }
    if (String(pr.headRefOid || '').toLowerCase() !== local.headSha) {
      throw new EnqueueError(`PR #${pr.number} head drifted to ${pr.headRefOid} while queued`)
    }
    if (pr.isInMergeQueue) {
      sawInQueue = true
      missingQueuePolls = 0
      missingAutoPolls = 0
      consecutiveTransientErrors = 0
      if (pr.mergeQueueEntry?.id) queueEntry = pr.mergeQueueEntry
    } else if (sawInQueue) {
      throw new EnqueueError(
        `PR #${pr.number} was ejected from Merge Queue (entry ${queueEntry?.id || 'unknown'}); inspect queue CI before retrying`,
      )
    } else if (options.auto && !queueEntry) {
      if (!pr.autoMergeRequest?.enabledAt) {
        consecutiveTransientErrors = 0
        missingAutoPolls += 1
        if (missingAutoPolls >= 2) {
          throw new EnqueueError(
            `PR #${pr.number} auto-merge was cleared before entering Merge Queue; inspect PR status before retrying`,
          )
        }
      } else {
        missingAutoPolls = 0
        let verdict
        try {
          verdict = await readChecksVerdict(options, local.headSha, deps, sleep, { maxAttempts: 1 })
          consecutiveTransientErrors = 0
        } catch (error) {
          if (!isTransientGhError(error)) throw error
          consecutiveTransientErrors += 1
          if (consecutiveTransientErrors >= maxTransientErrors) throw error
        }
        if (verdict && verdict.status === 'fail') {
          throw new EnqueueError(`required checks failed while auto-merge was armed: ${verdict.reason}`)
        }
      }
    } else {
      consecutiveTransientErrors = 0
      missingQueuePolls += 1
      if (missingQueuePolls >= 2) {
        throw new EnqueueError(
          `PR #${pr.number} was ejected from Merge Queue (entry ${queueEntry?.id || 'unknown'}); inspect queue CI before retrying`,
        )
      }
    }
    if (now() >= deadline) {
      const label = queueEntry ? `Merge Queue entry ${queueEntry.id}` : `auto-merge PR #${options.pr}`
      throw new EnqueueError(`timed out waiting for ${label}`, 2)
    }
    await sleep(Math.min(options.intervalMs, deadline - now()))
  }
}

export async function main(argv = process.argv.slice(2), deps = {}) {
  let options
  try {
    options = parseArgs(argv)
  } catch (error) {
    process.stderr.write(`[pr-enqueue] ${error.message}\n`)
    return 2
  }
  try {
    const result = await enqueueReviewedPr(options, deps)
    if (options.json) process.stdout.write(`${JSON.stringify(result, null, 2)}\n`)
    else process.stdout.write(`[pr-enqueue] ${result.status.toUpperCase()} PR #${result.pr} (${result.headSha})\n`)
    return 0
  } catch (error) {
    const code = error instanceof EnqueueError ? error.exitCode : 1
    process.stderr.write(`[pr-enqueue] ${error.message}\n`)
    return code
  }
}

if (
  process.argv[1] &&
  existsSync(process.argv[1]) &&
  realpathSync(process.argv[1]) === realpathSync(fileURLToPath(import.meta.url))
) {
  process.exitCode = await main()
}
