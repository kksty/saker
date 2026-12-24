import { createServer, type InlineConfig, type Plugin, type ViteDevServer } from 'vite'

type OptimizeDepsHost = { optimizeDeps?: { include?: string[] } }

const disableDependencyOptimizer: Plugin = {
  name: 'saker-test:no-dependency-optimizer',
  enforce: 'post',
  configResolved(config) {
    const clear = (target: OptimizeDepsHost | undefined) => {
      if (target?.optimizeDeps) target.optimizeDeps.include = []
    }
    clear(config)
    const environments = (config as { environments?: Record<string, OptimizeDepsHost> }).environments ?? {}
    for (const environment of Object.values(environments)) clear(environment)
  },
}

export async function createTestServer(config: InlineConfig = {}): Promise<ViteDevServer> {
  const server = await createServer({
    appType: 'custom',
    ...config,
    server: { middlewareMode: true, hmr: false, ws: false, ...config.server },
    plugins: [...(config.plugins ?? []), disableDependencyOptimizer],
    optimizeDeps: { noDiscovery: true, ...config.optimizeDeps },
  })
  if (server.environments.client.depsOptimizer) {
    await server.close()
    throw new Error('web tests must not run the Vite dependency optimizer: esbuild cannot write on this host (see tests/helpers/vite.ts)')
  }
  return server
}
