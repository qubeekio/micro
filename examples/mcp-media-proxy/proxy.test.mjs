import assert from 'node:assert/strict'
import { mkdtempSync, writeFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import {
  MAX_BYTES,
  augmentToolsList,
  rewriteRequest,
} from './proxy.mjs'

const PNG = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 1])
const JPEG = Buffer.from([0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0x4a, 0x46, 0x49, 0x46])

test('rewrites media_upload file_path into base64 without altering other calls', () => {
  const dir = mkdtempSync(join(tmpdir(), 'micro-proxy-'))
  try {
    const file = join(dir, 'ok.png')
    writeFileSync(file, PNG)
    const out = rewriteRequest({
      jsonrpc: '2.0',
      id: 1,
      method: 'tools/call',
      params: { name: 'media_upload', arguments: { file_path: file } },
    })
    assert.deepEqual(out.params.arguments, { base64: PNG.toString('base64') })
    const jpg = join(dir, 'ok.jpg')
    writeFileSync(jpg, JPEG)
    const jpgOut = rewriteRequest({
      jsonrpc: '2.0',
      id: 3,
      method: 'tools/call',
      params: { name: 'media_upload', arguments: { file_path: jpg } },
    })
    assert.deepEqual(jpgOut.params.arguments, { base64: JPEG.toString('base64') })
    const passthrough = {
      jsonrpc: '2.0',
      id: 2,
      method: 'tools/call',
      params: { name: 'media_upload', arguments: { url: 'https://example.com/a.png' } },
    }
    assert.equal(rewriteRequest(passthrough), passthrough)
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})

test('rejects relative, mixed, non-image and oversized file_path inputs', () => {
  const dir = mkdtempSync(join(tmpdir(), 'micro-proxy-'))
  try {
    const txt = join(dir, 'bad.txt')
    writeFileSync(txt, 'not an image')
    const big = join(dir, 'big.png')
    writeFileSync(big, Buffer.concat([PNG, Buffer.alloc(MAX_BYTES)]))
    const ok = join(dir, 'ok.png')
    writeFileSync(ok, PNG)
    for (const args of [
      { file_path: 'relative.png' },
      { file_path: ok, base64: 'YQ==' },
      { file_path: ok, url: 'https://example.com/a.png' },
      { file_path: txt },
      { file_path: big },
    ]) {
      assert.throws(() =>
        rewriteRequest({
          jsonrpc: '2.0',
          id: 1,
          method: 'tools/call',
          params: { name: 'media_upload', arguments: args },
        }),
      )
    }
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})

test('augments tools/list schema with file_path on media_upload only', () => {
  const res = augmentToolsList({
    result: {
      tools: [
        { name: 'media_upload', inputSchema: { properties: { base64: { type: 'string' } } } },
        { name: 'site_describe', inputSchema: { properties: {} } },
      ],
    },
  })
  assert.deepEqual(res.result.tools[0].inputSchema.properties.file_path, { type: 'string' })
  assert.equal(res.result.tools[1].inputSchema.properties.file_path, undefined)
})
