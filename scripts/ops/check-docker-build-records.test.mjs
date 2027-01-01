import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const checker = fileURLToPath(new URL('./check-docker-build-records.rb', import.meta.url))

test('Docker build record gate checks the effective upload setting on new workflows', () => {
  const root = mkdtempSync(join(tmpdir(), 'docker-record-gate-'))
  try {
    mkdirSync(join(root, '.github/workflows'), { recursive: true })
    const file = join(root, '.github/workflows/new-image.yaml')
    const build = "      - uses: 'docker/build-push-action@v7'\n"
    for (const [name, workflowEnv, steps, exit] of [
      ['default upload', '', build, 1],
      ['step opt-out', '', build + "        env: { DOCKER_BUILD_RECORD_UPLOAD: 'false' }\n", 0],
      ['inherited opt-out', "env: { DOCKER_BUILD_RECORD_UPLOAD: 'false' }\n", build, 0],
      ['step re-enables upload', "env: { DOCKER_BUILD_RECORD_UPLOAD: 'false' }\n",
        build + "        env: { DOCKER_BUILD_RECORD_UPLOAD: 'true' }\n", 1],
      ['unrelated step', '', '      - run: echo build\n', 0],
    ]) {
      writeFileSync(file, workflowEnv + 'jobs:\n  build:\n    steps:\n' + steps)
      const result = spawnSync('ruby', [checker], { cwd: root, encoding: 'utf8' })
      assert.ifError(result.error)
      assert.equal(result.status, exit, name)
      if (exit) assert.match(result.stderr, /new-image\.yaml: .*DOCKER_BUILD_RECORD_UPLOAD to false/, name)
    }
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})
