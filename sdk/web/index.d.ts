import type { ComponentType, Context } from 'react'

export type UIIdentity = Readonly<{
  pluginId: string
  release: string
  generation: string
  contributionId: string
  bindingId: string
  bindingRevision: string
  mountId: string
}>
export type UIScope = {
  readonly signal: AbortSignal
  onDispose(cleanup: () => void | Promise<void>): () => void
}
export type Connection = 'loading' | 'live' | 'retrying' | 'revoked' | 'error'
export type ApplicationAPI = {
  query<T>(queryId: string, input: unknown): Promise<T>
  watch<T>(queryId: string, input: unknown, receive: (data: T) => void, status: (state: Connection) => void): () => void
  command<T>(commandId: string, input: unknown): Promise<T>
  pending(commandId: string): boolean
  pendingRequest<T>(commandId: string): {operationId: string, input: T} | null
  reconcile<T>(commandId: string, retrySameOperation?: boolean): Promise<T | null>
}
export type UIPluginContext = Readonly<{identity: UIIdentity, scope: UIScope, api: ApplicationAPI}>
export type UIPlugin = {components: Record<string, ComponentType<{value: unknown}>>}
export type Activate = (context: UIPluginContext) => Promise<UIPlugin>
export type Shell = Readonly<{theme: 'light' | 'dark', recordId: string, navigate: (id: string) => void}>
export declare function useTheme(): Shell['theme']
export declare function useRoute(): Pick<Shell, 'recordId' | 'navigate'>
export declare class APIError extends Error {
  constructor(code: string, action: string, retry: string, operationId?: string)
  readonly code: string
  readonly action: string
  readonly retry: string
  readonly operationId?: string
}

// Host entry points are version-locked with the shell.
export declare const ShellContext: Context<Shell | null>
export declare function createScope(): {
  scope: UIScope
  abort(): void
  dispose(): Promise<void>
}
export declare function createAPI(options: {
  identity: UIIdentity, scope: UIScope, session: string, application: string,
  contracts: Record<string, string>, current: () => boolean,
  invalid: (reason: string) => void
}): ApplicationAPI
