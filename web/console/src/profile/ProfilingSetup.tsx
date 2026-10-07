import { useState } from 'react'

import { useT } from '../i18n/I18nProvider'
import { copyText } from '../logs/selection'
import '../routes/logs.css'

/*
 * How a service gets onto this page.
 *
 * Three routes, in the order most people have them available: a Pyroscope
 * SDK — one package and four lines for Node, Python, Java, .NET, Ruby and
 * Go — pointed at HELIOS instead of a Pyroscope server; a pprof file posted
 * from a Go process; or nothing at all, because the API profiles itself.
 * The snippets carry this console's own address so a paste works as is.
 */

type Lang = 'node' | 'python' | 'go' | 'java' | 'dotnet' | 'curl'

const LANGS: Lang[] = ['node', 'python', 'go', 'java', 'dotnet', 'curl']

export function ProfilingSetup({ compact = false }: { compact?: boolean }) {
  const t = useT()
  const [lang, setLang] = useState<Lang>('node')
  const [copied, setCopied] = useState(false)
  const origin = typeof window === 'undefined' ? 'https://helios.example' : window.location.origin
  const server = `${origin}/api/v1/ingest/pyroscope`
  const snippet = snippets(lang, server, origin)

  return (
    <div className={compact ? 'profile-setup profile-setup-compact' : 'profile-setup'}>
      <p className="profile-setup-lead">{t('profiles.setup.lead')}</p>
      <div className="profile-setup-tabs" role="tablist">
        {LANGS.map((name) => (
          <button
            key={name}
            type="button"
            role="tab"
            aria-selected={lang === name}
            className={lang === name ? 'log-tab log-tab-active' : 'log-tab'}
            onClick={() => {
              setLang(name)
              setCopied(false)
            }}
          >
            {t(`profiles.setup.lang.${name}`)}
          </button>
        ))}
      </div>
      <div className="profile-setup-code">
        <pre>{snippet}</pre>
        <button
          type="button"
          className="button"
          onClick={() => void copyText(snippet).then((ok) => setCopied(ok))}
        >
          {copied ? t('profiles.setup.copied') : t('profiles.setup.copy')}
        </button>
      </div>
      <ul className="profile-setup-notes">
        <li>{t('profiles.setup.key')}</li>
        <li>{t('profiles.setup.self')}</li>
      </ul>
    </div>
  )
}

function snippets(lang: Lang, server: string, origin: string): string {
  switch (lang) {
    case 'node':
      return `npm install @pyroscope/nodejs

// as early as possible in the process
const Pyroscope = require('@pyroscope/nodejs')
Pyroscope.init({
  serverAddress: '${server}',
  appName: 'my-service',
  authToken: process.env.HELIOS_INGEST_KEY,
  tags: { env: 'production' },
})
Pyroscope.start()`
    case 'python':
      return `pip install pyroscope-io

import os, pyroscope
pyroscope.configure(
    application_name="my-service",
    server_address="${server}",
    auth_token=os.environ["HELIOS_INGEST_KEY"],
    tags={"env": "production"},
)`
    case 'go':
      return `go get github.com/grafana/pyroscope-go

pyroscope.Start(pyroscope.Config{
    ApplicationName: "my-service",
    ServerAddress:   "${server}",
    AuthToken:       os.Getenv("HELIOS_INGEST_KEY"),
    Tags:            map[string]string{"env": "production"},
    ProfileTypes: []pyroscope.ProfileType{
        pyroscope.ProfileCPU, pyroscope.ProfileInuseSpace, pyroscope.ProfileGoroutines,
    },
})`
    case 'java':
      return `# pyroscope.jar from github.com/grafana/pyroscope-java/releases
java -javaagent:pyroscope.jar \\
  -Dpyroscope.application.name=my-service \\
  -Dpyroscope.server.address=${server} \\
  -Dpyroscope.auth.token=$HELIOS_INGEST_KEY \\
  -Dpyroscope.format=collapsed \\
  -jar app.jar`
    case 'dotnet':
      return `# Pyroscope .NET profiler (github.com/grafana/pyroscope-dotnet)
PYROSCOPE_APPLICATION_NAME=my-service
PYROSCOPE_SERVER_ADDRESS=${server}
PYROSCOPE_AUTH_TOKEN=$HELIOS_INGEST_KEY
PYROSCOPE_PROFILING_ENABLED=1
CORECLR_ENABLE_PROFILING=1
CORECLR_PROFILER={BD1A650D-AC5D-4896-B64F-D6FA25D6B26A}
CORECLR_PROFILER_PATH=/dotnet/Pyroscope.Profiler.Native.so`
    case 'curl':
      return `# any pprof file, e.g. from net/http/pprof
curl -s "http://my-service:6060/debug/pprof/profile?seconds=30" -o cpu.pprof
curl -X POST "${origin}/api/v1/ingest/profiles?service=my-service&type=cpu&env=production" \\
  -H "Authorization: Bearer $HELIOS_INGEST_KEY" \\
  --data-binary @cpu.pprof`
  }
}
