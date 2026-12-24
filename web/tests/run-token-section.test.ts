import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const runs = await readFile(fileURLToPath(new URL('../src/views/Runs.tsx', import.meta.url)), 'utf8')

test('the run detail mounts the token split', () => {
  assert.match(runs, /<RunTokenSection key=\{`tokens-\$\{current\.id\}`\} runID=\{current\.id\} \/>/)
  assert.match(runs, /<TokenBreakdownCard breakdown=\{usage\.data\} error=\{usage\.error\} loading=\{usage\.loading\} \/>/)
})

test('the split is read only after the disclosure opens', () => {
  assert.match(runs, /open \? api\.usageBreakdown\(\) : Promise\.resolve\(undefined\)/, 'the read has to be gated on the disclosure being open')
  assert.match(runs, /Promise\.resolve\(undefined\)\), \[open\]\)/, 'the gate has to re-run when the disclosure toggles')
})

test('the summary states the scope, so the numbers are not read as this run\'s', () => {
  assert.match(runs, /本项目 Token 记账（与所选 run 无关）/)
  assert.match(runs, /本项目累计，与所选 run 无关/)
})
