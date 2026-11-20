import canvas from './canvas'
import cluster from './cluster'
import git from './git'
import network from './network'
import notification from './notification'
import type { PluginDefinition } from './types'

/** The UI of the plugins this distribution includes, as the backend lists them. */
export const plugins: PluginDefinition[] = [notification, git, canvas, network, cluster]
