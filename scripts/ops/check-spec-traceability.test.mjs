import test from 'node:test'
import assert from 'node:assert/strict'
import { normalizeThousandsSeparators } from './check-spec-traceability.mjs'

test('normalizes standard 3-digit thousands separators in prose and quotes', () => {
  assert.equal(normalizeThousandsSeparators('65,536 tokens'), '65536 tokens')
  assert.equal(normalizeThousandsSeparators('最多1,048,576个字符'), '最多1048576个字符')
  assert.equal(normalizeThousandsSeparators('file limit 5,242,880 bytes and 128,000 ctx'), 'file limit 5242880 bytes and 128000 ctx')
})

test('does not join non-thousands comma-separated numbers into fake limits', () => {
  assert.equal(normalizeThousandsSeparators('options 1,2'), 'options 1,2')
  assert.equal(normalizeThousandsSeparators('depths 4,6,8'), 'depths 4,6,8')
  assert.equal(normalizeThousandsSeparators('values 50,2128'), 'values 50,2128')
  assert.equal(normalizeThousandsSeparators('bad 1,000,2'), 'bad 1,000,2')
  assert.equal(normalizeThousandsSeparators('bad 2,1,000'), 'bad 2,1,000')
})
