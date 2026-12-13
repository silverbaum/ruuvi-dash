// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

import { spawnSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { parseEnv } from 'node:util'

const config = parseEnv(readFileSync('.env.local', 'utf8'))
const { status, error } = spawnSync(
  'go',
  ['test', '-tags=liveanalysis', '-count=1', '-v', '-run', '^TestLiveAnalysis$', '.'],
  {
    stdio: 'inherit',
    env: {
      ...process.env,
      OPENAI_API_KEY: config.OPENAI_API_KEY || '',
      OPENAI_MODEL: config.OPENAI_MODEL || '',
      RUUVIDASH_AI_REASONING_EFFORT: config.RUUVIDASH_AI_REASONING_EFFORT || 'low',
    },
  },
)
if (error) throw error
process.exitCode = status ?? 1
