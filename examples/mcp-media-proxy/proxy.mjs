// Zero-dependency stdio MCP proxy that rewrites media_upload({ file_path })
// to media_upload({ base64 }) locally so image bytes never enter LLM context.
import { constants, openSync, fstatSync, readSync, closeSync } from 'node:fs'
import { isAbsolute } from 'node:path'
import { createInterface } from 'node:readline'
import { pathToFileURL } from 'node:url'

export const MAX_BYTES = 10 << 20

export function isAllowedImage(buf) {
  if (buf.length < 8) return false
  const isJPEG = buf[0] === 0xff && buf[1] === 0xd8 && buf[2] === 0xff
  const isPNG =
    buf[0] === 0x89 &&
    buf[1] === 0x50 &&
    buf[2] === 0x4e &&
    buf[3] === 0x47 &&
    buf[4] === 0x0d &&
    buf[5] === 0x0a &&
    buf[6] === 0x1a &&
    buf[7] === 0x0a
  return isJPEG || isPNG
}

export function readImageAsBase64(filePath) {
  if (typeof filePath !== 'string' || !filePath || !isAbsolute(filePath)) {
    throw new Error('file_path must be an absolute path')
  }
  const fd = openSync(filePath, constants.O_RDONLY | constants.O_NONBLOCK)
  try {
    const st = fstatSync(fd)
    if (!st.isFile() || st.size === 0 || st.size > MAX_BYTES) {
      throw new Error('file_path must be a regular file up to 10 MiB')
    }
    const buf = Buffer.allocUnsafe(st.size)
    let offset = 0
    while (offset < st.size) {
      const n = readSync(fd, buf, offset, st.size - offset, null)
      if (n === 0) break
      offset += n
    }
    const data = buf.subarray(0, offset)
    if (data.length === 0 || data.length > MAX_BYTES || !isAllowedImage(data)) {
      throw new Error('file_path must contain a JPEG or PNG image up to 10 MiB')
    }
    return data.toString('base64')
  } finally {
    closeSync(fd)
  }
}

export function rewriteRequest(msg) {
  if (
    msg?.method !== 'tools/call' ||
    msg?.params?.name !== 'media_upload' ||
    !msg?.params?.arguments ||
    typeof msg.params.arguments !== 'object' ||
    !Object.hasOwn(msg.params.arguments, 'file_path')
  ) {
    return msg
  }
  const args = msg.params.arguments
  const keys = Object.keys(args)
  if (keys.length !== 1) {
    throw new Error('media_upload accepts exactly one of base64, url or file_path')
  }
  return {
    ...msg,
    params: {
      ...msg.params,
      arguments: { base64: readImageAsBase64(args.file_path) },
    },
  }
}

export function augmentToolsList(response) {
  const tools = response?.result?.tools
  if (!Array.isArray(tools)) return response
  for (const tool of tools) {
    if (tool?.name === 'media_upload' && tool?.inputSchema?.properties) {
      tool.inputSchema.properties.file_path = { type: 'string' }
      tool.description =
        'Upload a JPEG or PNG (up to 10 MiB) using one of file_path (local file read by proxy), url (public https), or base64. Pass the private original id to media_render.'
    }
  }
  return response
}

async function main() {
  const targetUrl = process.env.MICRO_MCP_URL || 'http://127.0.0.1:8082/mcp'
  const auth = process.env.MICRO_MCP_AUTHORIZATION || ''
  if (!auth) {
    console.error('MICRO_MCP_AUTHORIZATION is required')
    process.exit(2)
  }
  const rl = createInterface({ input: process.stdin, crlfDelay: Infinity })
  for await (const line of rl) {
    if (!line.trim()) continue
    let msg
    try {
      msg = JSON.parse(line)
    } catch {
      continue
    }
    try {
      const outgoing = rewriteRequest(msg)
      const res = await fetch(targetUrl, {
        method: 'POST',
        headers: {
          Authorization: auth,
          'Content-Type': 'application/json',
          Accept: 'application/json',
        },
        body: JSON.stringify(outgoing),
      })
      if (res.status === 202) continue
      if (!res.ok) {
        throw new Error(`upstream MCP returned HTTP ${res.status}`)
      }
      const body = await res.json()
      process.stdout.write(`${JSON.stringify(augmentToolsList(body))}\n`)
    } catch (err) {
      if (msg.id !== undefined) {
        process.stdout.write(
          `${JSON.stringify({
            jsonrpc: '2.0',
            id: msg.id,
            result: {
              isError: true,
              content: [{ type: 'text', text: err instanceof Error ? err.message : 'proxy error' }],
            },
          })}\n`,
        )
      }
    }
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main()
}
