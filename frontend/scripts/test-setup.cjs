// Preloaded into every compiled test (node --require): gives Node what Vite gives the app.
// '@/x' resolves to src/x of the compiled copy the importing file belongs to, and
// static assets load as their path string, since tsc copies neither alias nor asset.
const Module = require('node:module')
const fs = require('node:fs')
const path = require('node:path')

const ASSET_EXTENSIONS = ['.jpg', '.jpeg', '.png', '.svg', '.webp', '.gif', '.css']

const originalResolveFilename = Module._resolveFilename

Module._resolveFilename = function resolveAliasAndAssets(request, parent, ...rest) {
  const parentDir = parent && parent.filename ? path.dirname(parent.filename) : process.cwd()

  if (request.startsWith('@/')) {
    const srcRoot = compiledSrcRoot(parentDir)
    if (srcRoot) request = path.join(srcRoot, request.slice(2))
  }

  if (ASSET_EXTENSIONS.includes(path.extname(request))) {
    return path.isAbsolute(request) ? request : path.resolve(parentDir, request)
  }

  return originalResolveFilename.call(this, request, parent, ...rest)
}

for (const extension of ASSET_EXTENSIONS) {
  Module._extensions[extension] = (module, filename) => {
    module.exports = { __esModule: true, default: filename }
  }
}

// compiledSrcRoot finds the src directory of the compiled tree that holds dir.
function compiledSrcRoot(dir) {
  for (let current = dir; ; current = path.dirname(current)) {
    const candidate = path.join(current, 'src')
    if (fs.existsSync(candidate) && fs.existsSync(path.join(current, 'tests'))) return candidate
    if (path.dirname(current) === current) return undefined
  }
}
