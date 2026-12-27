import assert from 'node:assert/strict'
import test from 'node:test'
import { REQUIRED_HEADINGS } from './check-pr-body.mjs'
import { EnqueueError, enqueueReviewedPr, parseArgs, verifyIndependentReview } from './pr-enqueue.mjs'

const HEAD_SHA = 'a'.repeat(40)
const MERGE_SHA = 'b'.repeat(40)
const TREE_SHA = 'c'.repeat(40)

function makePrBody({ sha = HEAD_SHA, verdict = 'APPROVE' } = {}) {
  return REQUIRED_HEADINGS.map((heading) => {
    if (heading === '## Files') {
      return `${heading}\n\n| Path | Why |\n| --- | --- |\n| \`scripts/ops/pr-enqueue.mjs\` | 新增入队脚本 |`
    }
    if (heading === '## Independent review') {
      return `${heading}\n\n- Reviewed commit SHA: \`${sha}\`\n- Verdict: \`${verdict}\`\n- Verification evidence checked: ok\n- Gaps in verification: none`
    }
    return `${heading}\n\n- 已核对事实`
  }).join('\n\n')
}

function makePr(overrides = {}) {
  return {
    id: 'PR_kwDO123',
    number: 180,
    url: 'https://github.com/omnimux-ai/omnimux-gateway/pull/180',
    body: makePrBody(),
    state: 'OPEN',
    isDraft: false,
    isMergeQueueEnabled: true,
    isInMergeQueue: false,
    headRefName: 'feat/auto-merge-workflow',
    headRefOid: HEAD_SHA,
    headRepository: { nameWithOwner: 'omnimux-ai/omnimux-gateway' },
    baseRefName: 'main',
    baseRef: { target: { oid: 'd'.repeat(40) } },
    mergeQueueEntry: null,
    mergedAt: null,
    mergeCommit: null,
    comments: { nodes: [] },
    reviews: { nodes: [] },
    ...overrides,
  }
}

function baseDeps(prOrSequence, extra = {}) {
  const queue = Array.isArray(prOrSequence) ? [...prOrSequence] : [prOrSequence]
  let currentPr = queue[0]
  const enqueueCalls = []
  return {
    enqueueCalls,
    inspectLocalWorktree: () => ({
      root: '/tmp/wt',
      branch: 'feat/auto-merge-workflow',
      headSha: HEAD_SHA,
    }),
    checkMergeTree: () => TREE_SHA,
    readRequiredChecks: async () => [{ name: 'Backend vet, build, and test', appId: 15368 }],
    readCheckRuns: async () => [
      { name: 'Backend vet, build, and test', appId: 15368, status: 'COMPLETED', conclusion: 'SUCCESS' },
    ],
    queryPr: async () => ({
      number: 180,
      url: 'https://github.com/omnimux-ai/omnimux-gateway/pull/180',
      state: 'OPEN',
      headRefOid: HEAD_SHA,
      baseRefName: 'main',
      statusCheckRollup: [{ name: 'Backend vet, build, and test', status: 'COMPLETED', conclusion: 'SUCCESS' }],
      mergedAt: null,
      mergeCommit: null,
    }),
    sleep: async () => {},
    remote: {
      readPr: async () => {
        if (queue.length > 0) currentPr = queue.shift()
        return currentPr
      },
      enqueue: async (id, head) => {
        enqueueCalls.push({ id, head })
        return { id: 'MQE_1', position: 1, state: 'QUEUED' }
      },
    },
    ...extra,
  }
}

test('verifyIndependentReview validates SHA binding across PR body, comments, and reviews', () => {
  const bodyPass = verifyIndependentReview(makePr(), HEAD_SHA)
  assert.equal(bodyPass.ok, true)
  assert.equal(bodyPass.source, 'pr-body')

  const commentPass = verifyIndependentReview(
    makePr({
      body: makePrBody({ sha: 'f'.repeat(40) }),
      comments: {
        nodes: [{ body: `Independent PR Review: **PASS** (bound to final head SHA \`${HEAD_SHA}\`).` }],
      },
    }),
    HEAD_SHA,
  )
  assert.equal(commentPass.ok, true)
  assert.equal(commentPass.source, 'pr-comment-or-review')

  const stale = verifyIndependentReview(makePr({ body: makePrBody({ sha: 'e'.repeat(40) }) }), HEAD_SHA)
  assert.equal(stale.ok, false)

  const blocked = verifyIndependentReview(makePr({ body: makePrBody({ verdict: 'BLOCK' }) }), HEAD_SHA)
  assert.equal(blocked.ok, false)

  const blockedLater = verifyIndependentReview(
    makePr({
      comments: {
        nodes: [
          { body: `Independent Review: PASS ${HEAD_SHA}`, createdAt: '2026-12-01T10:00:00Z' },
          { body: `Independent Review: BLOCK ${HEAD_SHA}`, createdAt: '2026-12-01T10:05:00Z' },
        ],
      },
    }),
    HEAD_SHA,
  )
  assert.equal(blockedLater.ok, false)

  // Earlier APPROVED GitHub review must not override a later BLOCK PR comment.
  const approvedThenBlockedComment = verifyIndependentReview(
    makePr({
      body: makePrBody({ sha: 'e'.repeat(40) }),
      reviews: {
        nodes: [
          {
            state: 'APPROVED',
            body: `Approved ${HEAD_SHA}`,
            commit: { oid: HEAD_SHA },
            submittedAt: '2026-12-01T09:00:00Z',
          },
        ],
      },
      comments: {
        nodes: [
          { body: `Independent Review: BLOCK ${HEAD_SHA}`, createdAt: '2026-12-01T10:00:00Z' },
        ],
      },
    }),
    HEAD_SHA,
  )
  assert.equal(approvedThenBlockedComment.ok, false)

  // A stale BLOCK in PR body for an older SHA must not block a PASS comment on the new head SHA.
  const staleBodyBlockNewCommentPass = verifyIndependentReview(
    makePr({
      body: makePrBody({ sha: 'e'.repeat(40), verdict: 'BLOCK' }),
      comments: {
        nodes: [
          { body: `Independent PR Review: PASS ${HEAD_SHA}`, createdAt: '2026-12-01T11:00:00Z' },
        ],
      },
    }),
    HEAD_SHA,
  )
  assert.equal(staleBodyBlockNewCommentPass.ok, true)
  assert.equal(staleBodyBlockNewCommentPass.source, 'pr-comment-or-review')

  // Markdown-formatted Verdict keys and zero-blocker parenthetical notes should parse accurately
  // in both PR body and PR comments/reviews.
  const markdownBodyPass = verifyIndependentReview(
    makePr({
      body: makePrBody().replace('- Verdict: `APPROVE`', '- **Verdict:** `PASS` (0 BLOCK findings)'),
    }),
    HEAD_SHA,
  )
  assert.equal(markdownBodyPass.ok, true)

  const markdownCommentZeroBlockersPass = verifyIndependentReview(
    makePr({
      body: makePrBody({ sha: 'f'.repeat(40) }),
      comments: {
        nodes: [
          {
            body: `- \`headSha\`: \`${HEAD_SHA}\`\n- \`verdict\`: \`PASS\` (0 BLOCK findings)`,
            createdAt: '2026-12-01T11:10:00Z',
          },
        ],
      },
    }),
    HEAD_SHA,
  )
  assert.equal(markdownCommentZeroBlockersPass.ok, true)

  const boldColonPassComment = verifyIndependentReview(
    makePr({
      body: makePrBody({ sha: 'f'.repeat(40) }),
      comments: {
        nodes: [
          {
            body: `**Independent PR Review:** \`PASS\` ${HEAD_SHA}`,
            createdAt: '2026-12-01T11:15:00Z',
          },
        ],
      },
    }),
    HEAD_SHA,
  )
  assert.equal(boldColonPassComment.ok, true)

  const boldColonBlockOverridesBody = verifyIndependentReview(
    makePr({
      body: makePrBody(),
      comments: {
        nodes: [
          {
            body: `- **Verdict:** \`BLOCK\` ${HEAD_SHA}`,
            createdAt: '2026-12-01T11:20:00Z',
          },
        ],
      },
    }),
    HEAD_SHA,
  )
  assert.equal(boldColonBlockOverridesBody.ok, false)
})

test('enqueueReviewedPr supports dry-run, enqueue-only, and --wait until MERGED (including BEHIND PRs)', async () => {
  const dryDeps = baseDeps(makePr())
  const dry = await enqueueReviewedPr(parseArgs(['--pr', '180', '--dry-run']), dryDeps)
  assert.equal(dry.status, 'dry-run')
  assert.equal(dryDeps.enqueueCalls.length, 0)

  const enqueueDeps = baseDeps(makePr())
  const enqueued = await enqueueReviewedPr(parseArgs(['--pr', '180']), enqueueDeps)
  assert.equal(enqueued.status, 'enqueued')
  assert.equal(enqueued.queueId, 'MQE_1')
  assert.deepEqual(enqueueDeps.enqueueCalls, [{ id: 'PR_kwDO123', head: HEAD_SHA }])

  const waitDeps = baseDeps([
    makePr(),
    makePr({ isInMergeQueue: true, mergeQueueEntry: { id: 'MQE_1', position: 1, state: 'QUEUED' } }),
    makePr({
      state: 'MERGED',
      isInMergeQueue: false,
      mergedAt: '2026-12-01T13:00:00Z',
      mergeCommit: { oid: MERGE_SHA },
    }),
  ])
  const merged = await enqueueReviewedPr(parseArgs(['--pr', '180', '--wait']), waitDeps)
  assert.equal(merged.status, 'merged')
  assert.equal(merged.mergeCommit, MERGE_SHA)
})

test('refuses dirty merge-tree, failing checks, head drift, and fails fast on Merge Queue ejection', async () => {
  await assert.rejects(
    () =>
      enqueueReviewedPr(
        parseArgs(['--pr', '180']),
        baseDeps(makePr(), {
          checkMergeTree: () => {
            throw new EnqueueError('DIRTY: conflicts with origin/main')
          },
        }),
      ),
    /DIRTY/,
  )

  await assert.rejects(
    () =>
      enqueueReviewedPr(
        parseArgs(['--pr', '180']),
        baseDeps(makePr(), {
          readCheckRuns: async () => [
            { name: 'Backend vet, build, and test', appId: 15368, status: 'COMPLETED', conclusion: 'FAILURE' },
          ],
          queryPr: async () => ({
            number: 180,
            state: 'OPEN',
            headRefOid: HEAD_SHA,
            baseRefName: 'main',
            statusCheckRollup: [{ name: 'Backend vet, build, and test', status: 'COMPLETED', conclusion: 'FAILURE' }],
          }),
        }),
      ),
    /required checks not ready/,
  )

  const delayedReplicaDeps = baseDeps([
    makePr(),
    makePr({ isInMergeQueue: false, state: 'OPEN' }),
    makePr({ isInMergeQueue: true, mergeQueueEntry: { id: 'MQE_1', position: 1, state: 'QUEUED' } }),
    makePr({
      state: 'MERGED',
      isInMergeQueue: false,
      mergedAt: '2026-12-01T13:01:00Z',
      mergeCommit: { oid: MERGE_SHA },
    }),
  ])
  const delayedMerged = await enqueueReviewedPr(parseArgs(['--pr', '180', '--wait']), delayedReplicaDeps)
  assert.equal(delayedMerged.status, 'merged')
  assert.equal(delayedMerged.mergeCommit, MERGE_SHA)

  await assert.rejects(
    () =>
      enqueueReviewedPr(
        parseArgs(['--pr', '180', '--wait']),
        baseDeps([
          makePr(),
          makePr({ isInMergeQueue: true, mergeQueueEntry: { id: 'MQE_1', position: 1, state: 'QUEUED' } }),
          makePr({ isInMergeQueue: false, state: 'OPEN' }),
        ]),
      ),
    /ejected from Merge Queue/,
  )
})

test('returns idempotent merged receipt when PR is already merged at exact headSha', async () => {
  const res = await enqueueReviewedPr(
    parseArgs(['--pr', '180', '--wait']),
    baseDeps(
      makePr({
        state: 'MERGED',
        mergedAt: '2026-12-01T12:59:00Z',
        mergeCommit: { oid: MERGE_SHA },
      }),
    ),
  )
  assert.equal(res.status, 'merged')
  assert.equal(res.mergeCommit, MERGE_SHA)
})

test('auto mode arms auto-merge when pending, enqueues directly when ready, handles clean-status race, and fails fast on failure', async () => {
  const pendingQuery = async () => ({
    number: 180,
    state: 'OPEN',
    headRefOid: HEAD_SHA,
    baseRefName: 'main',
    statusCheckRollup: [{ name: 'Backend vet, build, and test', status: 'IN_PROGRESS', conclusion: null }],
  })
  const pendingRuns = async () => [
    { name: 'Backend vet, build, and test', appId: 15368, status: 'IN_PROGRESS', conclusion: null },
  ]
  const autoCalls = []
  const armed = await enqueueReviewedPr(
    parseArgs(['--pr', '180', '--auto']),
    baseDeps(makePr(), {
      queryPr: pendingQuery,
      readCheckRuns: pendingRuns,
      remote: {
        readPr: async () => makePr(),
        enqueue: async () => {
          throw new Error('should not enqueue directly while checks pending')
        },
        enableAutoMerge: async (id, head) => {
          autoCalls.push({ id, head })
          return { enabledAt: '2026-12-27T13:30:00Z', mergeMethod: 'MERGE' }
        },
      },
    }),
  )
  assert.equal(armed.status, 'auto-merge-enabled')
  assert.equal(armed.autoMergeEnabledAt, '2026-12-27T13:30:00Z')
  assert.deepEqual(autoCalls, [{ id: 'PR_kwDO123', head: HEAD_SHA }])

  // Idempotent re-run when auto-merge is already armed
  let secondEnableCalled = false
  const alreadyArmed = await enqueueReviewedPr(
    parseArgs(['--pr', '180', '--auto']),
    baseDeps(
      makePr({ autoMergeRequest: { enabledAt: '2026-12-27T13:25:00Z', mergeMethod: 'MERGE' } }),
      {
        queryPr: pendingQuery,
        readCheckRuns: pendingRuns,
        remote: {
          readPr: async () =>
            makePr({ autoMergeRequest: { enabledAt: '2026-12-27T13:25:00Z', mergeMethod: 'MERGE' } }),
          enqueue: async () => {
            throw new Error('should not enqueue directly')
          },
          enableAutoMerge: async () => {
            secondEnableCalled = true
            return null
          },
        },
      },
    ),
  )
  assert.equal(alreadyArmed.status, 'auto-merge-enabled')
  assert.equal(secondEnableCalled, false)

  // Already-green PR enqueues immediately instead of calling enableAutoMerge
  const greenDeps = baseDeps(makePr())
  greenDeps.remote.enableAutoMerge = async () => {
    throw new Error('should not call enableAutoMerge when checks are green')
  }
  const greenEnqueued = await enqueueReviewedPr(parseArgs(['--pr', '180', '--auto']), greenDeps)
  assert.equal(greenEnqueued.status, 'enqueued')
  assert.equal(greenDeps.enqueueCalls.length, 1)

  // Race where GitHub reports clean status falls back to enqueue
  const raceEnqueueCalls = []
  const raceRes = await enqueueReviewedPr(
    parseArgs(['--pr', '180', '--auto']),
    baseDeps(makePr(), {
      queryPr: pendingQuery,
      readCheckRuns: pendingRuns,
      remote: {
        readPr: async () => makePr(),
        enableAutoMerge: async () => {
          throw new EnqueueError('GitHub GraphQL error: Pull request is in clean status')
        },
        enqueue: async (id, head) => {
          raceEnqueueCalls.push({ id, head })
          return { id: 'MQE_RACE', position: 1, state: 'QUEUED' }
        },
      },
    }),
  )
  assert.equal(raceRes.status, 'enqueued')
  assert.equal(raceRes.queueId, 'MQE_RACE')
  assert.deepEqual(raceEnqueueCalls, [{ id: 'PR_kwDO123', head: HEAD_SHA }])

  // Already-failed required check fails fast
  await assert.rejects(
    () =>
      enqueueReviewedPr(
        parseArgs(['--pr', '180', '--auto']),
        baseDeps(makePr(), {
          readCheckRuns: async () => [
            { name: 'Backend vet, build, and test', appId: 15368, status: 'COMPLETED', conclusion: 'FAILURE' },
          ],
          queryPr: async () => ({
            number: 180,
            state: 'OPEN',
            headRefOid: HEAD_SHA,
            baseRefName: 'main',
            statusCheckRollup: [{ name: 'Backend vet, build, and test', status: 'COMPLETED', conclusion: 'FAILURE' }],
          }),
        }),
      ),
    /required checks failed/,
  )
})

test('auto --wait transitions from auto-merge-enabled through queue to MERGED and retries transient read errors', async () => {
  let reads = 0
  const seq = [
    makePr(),
    new Error('Post "https://api.github.com/graphql": EOF'),
    makePr({ autoMergeRequest: { enabledAt: '2026-12-27T13:30:00Z', mergeMethod: 'MERGE' } }),
    makePr({ isInMergeQueue: true, mergeQueueEntry: { id: 'MQE_2', position: 1, state: 'QUEUED' } }),
    makePr({
      state: 'MERGED',
      isInMergeQueue: false,
      mergedAt: '2026-12-27T13:40:00Z',
      mergeCommit: { oid: MERGE_SHA },
    }),
  ]
  const res = await enqueueReviewedPr(
    parseArgs(['--pr', '180', '--auto', '--wait']),
    baseDeps(makePr(), {
      queryPr: async () => ({
        number: 180,
        state: 'OPEN',
        headRefOid: HEAD_SHA,
        baseRefName: 'main',
        statusCheckRollup: [{ name: 'Backend vet, build, and test', status: 'IN_PROGRESS', conclusion: null }],
      }),
      readCheckRuns: async () => [
        { name: 'Backend vet, build, and test', appId: 15368, status: 'IN_PROGRESS', conclusion: null },
      ],
      remote: {
        readPr: async () => {
          const item = seq[Math.min(reads++, seq.length - 1)]
          if (item instanceof Error) throw item
          return item
        },
        enableAutoMerge: async () => ({ enabledAt: '2026-12-27T13:30:00Z', mergeMethod: 'MERGE' }),
        enqueue: async () => {
          throw new Error('should not enqueue directly')
        },
      },
    }),
  )
  assert.equal(res.status, 'merged')
  assert.equal(res.mergeCommit, MERGE_SHA)

  // Fail fast if a required check fails while waiting on armed auto-merge
  let checkReads = 0
  await assert.rejects(
    () =>
      enqueueReviewedPr(
        parseArgs(['--pr', '180', '--auto', '--wait']),
        baseDeps(makePr(), {
          queryPr: async () => {
            checkReads += 1
            const failed = checkReads >= 2
            return {
              number: 180,
              state: 'OPEN',
              headRefOid: HEAD_SHA,
              baseRefName: 'main',
              statusCheckRollup: [
                {
                  name: 'Backend vet, build, and test',
                  status: failed ? 'COMPLETED' : 'IN_PROGRESS',
                  conclusion: failed ? 'FAILURE' : null,
                },
              ],
            }
          },
          readCheckRuns: async () => [
            {
              name: 'Backend vet, build, and test',
              appId: 15368,
              status: checkReads >= 2 ? 'COMPLETED' : 'IN_PROGRESS',
              conclusion: checkReads >= 2 ? 'FAILURE' : null,
            },
          ],
          remote: {
            readPr: async () =>
              makePr({ autoMergeRequest: { enabledAt: '2026-12-27T13:30:00Z', mergeMethod: 'MERGE' } }),
            enableAutoMerge: async () => ({ enabledAt: '2026-12-27T13:30:00Z', mergeMethod: 'MERGE' }),
          },
        }),
      ),
    /required checks failed while auto-merge was armed/,
  )

  // Persistent transient errors in REST check polling must still hit maxTransientErrors
  let restAttempt = 0
  await assert.rejects(
    () =>
      enqueueReviewedPr(
        parseArgs(['--pr', '180', '--auto', '--wait']),
        baseDeps(makePr(), {
          maxTransientErrors: 2,
          queryPr: async () => {
            restAttempt += 1
            if (restAttempt >= 2) throw new Error('HTTP 502 Bad Gateway')
            return {
              number: 180,
              state: 'OPEN',
              headRefOid: HEAD_SHA,
              baseRefName: 'main',
              statusCheckRollup: [{ name: 'Backend vet, build, and test', status: 'IN_PROGRESS', conclusion: null }],
            }
          },
          readCheckRuns: async () => [
            { name: 'Backend vet, build, and test', appId: 15368, status: 'IN_PROGRESS', conclusion: null },
          ],
          remote: {
            readPr: async () =>
              makePr({ autoMergeRequest: { enabledAt: '2026-12-27T13:30:00Z', mergeMethod: 'MERGE' } }),
            enableAutoMerge: async () => ({ enabledAt: '2026-12-27T13:30:00Z', mergeMethod: 'MERGE' }),
          },
        }),
      ),
    /502 Bad Gateway/,
  )

  assert.throws(() => parseArgs(['--pr', '180', '--auto', '--wait-checks']), /cannot be combined/)
})
