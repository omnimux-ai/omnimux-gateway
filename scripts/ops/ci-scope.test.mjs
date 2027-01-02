import assert from 'node:assert/strict'
import test from 'node:test'
import { classifyChangedFiles, resolveCiScope } from './ci-scope.mjs'

function flags(scope) {
  return {
    backend: scope.backend,
    frontend: scope.frontend,
    cli: scope.cli,
    cli_installer: scope.cli_installer,
    model_contract: scope.model_contract,
    python_services: scope.python_services,
  }
}

const ALL_TRUE = {
  backend: true,
  frontend: true,
  cli: true,
  cli_installer: true,
  model_contract: true,
  python_services: true,
}

const ALL_FALSE = {
  backend: false,
  frontend: false,
  cli: false,
  cli_installer: false,
  model_contract: false,
  python_services: false,
}

test('classifies pure frontend and pure backend diffs narrowly', () => {
  assert.deepEqual(flags(classifyChangedFiles(['web/src/hooks/use-top-nav-links.ts'])), {
    ...ALL_FALSE,
    frontend: true,
  })
  assert.deepEqual(flags(classifyChangedFiles(['service/influencer_motion_prompt.go'])), {
    ...ALL_FALSE,
    backend: true,
  })
  assert.deepEqual(flags(classifyChangedFiles(['scripts/ops/frontend-ci.py'])), {
    ...ALL_FALSE,
    frontend: true,
  })
  assert.deepEqual(flags(classifyChangedFiles(['.agents/rules/lessons.md'])), {
    ...ALL_FALSE,
    backend: true,
  })
  assert.deepEqual(flags(classifyChangedFiles(['.agents/rules/fork-hard-gates.md'])), {
    ...ALL_FALSE,
    backend: true,
  })
  assert.deepEqual(flags(classifyChangedFiles(['e2e/doc_parse_test.go'])), {
    ...ALL_FALSE,
    backend: true,
  })
  assert.deepEqual(flags(classifyChangedFiles(['tokenkit/count.go'])), {
    ...ALL_FALSE,
    backend: true,
  })
  assert.deepEqual(flags(classifyChangedFiles(['services/motion-depth/depth_service.py'])), {
    ...ALL_FALSE,
    python_services: true,
  })
  assert.deepEqual(flags(classifyChangedFiles(['services/motion-face-lock/face_lock_service.py'])), {
    ...ALL_FALSE,
    python_services: true,
  })
  assert.deepEqual(flags(classifyChangedFiles(['services/inspiration/main.go'])), {
    ...ALL_FALSE,
    backend: true,
  })
})

test('expands cross-cutting files and cited repo: spec sources to every affected suite', () => {
  for (const file of [
    'web/public/images/demo.webp',
    'web/src/features/influencer/data/motion-explore.json',
    'web/src/features/influencer/lib/motion-visual-styles.ts',
    'router/umami-before-send.js',
    'relay/channel/openai/constants.go',
    'pkg/billingexpr/testdata/frontend_simulation.json',
    'service/influencer/data/taxonomy.json',
  ]) {
    assert.deepEqual(flags(classifyChangedFiles([file])), {
      ...ALL_FALSE,
      backend: true,
      frontend: true,
    }, file)
  }

  assert.deepEqual(flags(classifyChangedFiles(['docs/product/model-page-parity-checklist.json'])), {
    ...ALL_FALSE,
    frontend: true,
  })

  for (const file of [
    'modelcontracts/contracts.json',
    'docs/model-governance/specs/example.json',
    'scripts/ops/check-spec-hygiene.mjs',
  ]) {
    assert.deepEqual(flags(classifyChangedFiles([file])), {
      ...ALL_FALSE,
      backend: true,
      frontend: true,
      model_contract: true,
    }, file)
  }

  assert.deepEqual(flags(classifyChangedFiles(['scripts/ops/check-supplier-names.mjs'])), {
    ...ALL_FALSE,
    backend: true,
    model_contract: true,
  })

  // Dynamic repo: references from docs/model-governance/specs/*.json
  assert.deepEqual(flags(classifyChangedFiles(['docs/openapi/relay.json'])), {
    ...ALL_FALSE,
    model_contract: true,
  })
  assert.deepEqual(flags(classifyChangedFiles(['plugins/tasks/sora/plugin.js'])), {
    ...ALL_FALSE,
    backend: true,
    model_contract: true,
  })
  assert.deepEqual(flags(classifyChangedFiles(['router/relay-router.go'])), {
    ...ALL_FALSE,
    backend: true,
    model_contract: true,
  })
  assert.deepEqual(flags(classifyChangedFiles(['web/src/app.tsx'], { specRepoPaths: null })), ALL_TRUE)
})

test('classifies CLI and installer parity files accurately', () => {
  assert.deepEqual(flags(classifyChangedFiles(['cli/src/index.js'])), {
    ...ALL_FALSE,
    cli: true,
    backend: true,
  })
  assert.deepEqual(flags(classifyChangedFiles(['cli/scripts/install.sh'])), {
    ...ALL_FALSE,
    cli: true,
    cli_installer: true,
    backend: true,
  })
  assert.deepEqual(flags(classifyChangedFiles(['web/public/install.ps1'])), {
    ...ALL_FALSE,
    cli_installer: true,
    frontend: true,
    backend: true,
  })
  assert.deepEqual(flags(classifyChangedFiles(['scripts/ops/cli-release-guard.test.mjs'])), {
    ...ALL_FALSE,
    cli: true,
    backend: true,
  })
})

test('skips all six optional scopes on docs-only changes and unions mixed diffs', () => {
  assert.deepEqual(flags(classifyChangedFiles(['AGENTS.md', 'docs/brand/README.md'])), ALL_FALSE)
  assert.deepEqual(flags(classifyChangedFiles(['web/src/a.tsx', 'cli/src/b.js'])), {
    ...ALL_FALSE,
    frontend: true,
    cli: true,
    backend: true,
  })
})

test('fails closed on full-suite triggers, unknown files, empty diffs, and non-PR events', () => {
  for (const file of [
    '.github/workflows/ci.yml',
    'scripts/ops/ci-scope.mjs',
    'scripts/ops/ci-scope.test.mjs',
    'Dockerfile',
    'makefile',
    'newmodule/foo.txt',
  ]) {
    assert.deepEqual(flags(classifyChangedFiles([file])), ALL_TRUE, file)
  }
  assert.deepEqual(flags(classifyChangedFiles([])), ALL_TRUE)
  assert.deepEqual(flags(resolveCiScope({ event: 'schedule' })), ALL_TRUE)
  assert.deepEqual(flags(resolveCiScope({ event: 'workflow_dispatch' })), ALL_TRUE)

  const base = 'a'.repeat(40)
  const head = 'b'.repeat(40)
  const missingDiff = resolveCiScope(
    { event: 'pull_request', base, head },
    { run: () => ({ status: 1, stdout: '' }) },
  )
  assert.deepEqual(flags(missingDiff), ALL_TRUE)
  assert.deepEqual(missingDiff.reasons, ['git-diff-unavailable'])

  const rangesSeen = []
  const okRun = (_cmd, args) => {
    if (args[0] === 'cat-file') return { status: 0, stdout: '' }
    if (args[0] === 'diff') {
      rangesSeen.push(args[3])
      return { status: 0, stdout: 'web/src/app.tsx\n' }
    }
    return { status: 0, stdout: '' }
  }
  const prScope = resolveCiScope({ event: 'pull_request', base, head }, { run: okRun })
  assert.deepEqual(flags(prScope), { ...ALL_FALSE, frontend: true })
  const mgScope = resolveCiScope({ event: 'merge_group', base, head }, { run: okRun })
  assert.deepEqual(flags(mgScope), { ...ALL_FALSE, frontend: true })
  assert.deepEqual(rangesSeen, [`${base}...${head}`, `${base}..${head}`])
})
