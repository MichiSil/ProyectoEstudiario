import { useCallback, useEffect, useRef, useState } from 'react'
import clsx from 'clsx'
import { Navigate } from 'react-router-dom'
import { Activity, ExternalLink, RefreshCw } from 'lucide-react'
import { PageHeader } from '@/components/PageHeader'
import { Card } from '@/components/ui/Card'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { ApiErrorNotice } from '@/components/ApiErrorNotice'
import { adminApi } from '@/api/admin'
import type { ServiceHealth, ServiceStatus, SystemStatus } from '@/api/types'
import { useSession } from '@/app/providers/SessionProvider'

/** Cada cuánto se vuelve a consultar el estado mientras la pestaña está visible. */
const REFRESH_MS = 15_000

const HEALTH: Record<ServiceHealth, { label: string; tone: 'success' | 'warning' | 'danger'; dot: string }> = {
  ok: { label: 'Funciona', tone: 'success', dot: 'var(--color-success)' },
  degraded: { label: 'Con problemas', tone: 'warning', dot: 'var(--color-warning)' },
  down: { label: 'Caído', tone: 'danger', dot: 'var(--color-danger)' },
}

/**
 * Estado del sistema (sólo admin). Muestra lo que responde el api-gateway en
 * GET /api/admin/status: cada servicio e instancia, si funciona, cuánto tarda
 * y, para el foro, si el balanceador le manda pedidos. Las métricas
 * históricas y las alertas siguen en Grafana (ADR-011): el botón lo abre.
 */
export function SystemStatusScreen() {
  const { user } = useSession()
  if (user?.role !== 'admin') return <Navigate to="/" replace />
  return <SystemStatus />
}

function SystemStatus() {
  const [data, setData] = useState<SystemStatus | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [loading, setLoading] = useState(false)
  const inFlight = useRef(false)

  const load = useCallback(async () => {
    if (inFlight.current) return
    inFlight.current = true
    setLoading(true)
    try {
      setData(await adminApi.status())
      setError(null)
    } catch (err) {
      setError(err)
    } finally {
      inFlight.current = false
      setLoading(false)
    }
  }, [])

  // Se actualiza sola cada 15 s, sólo con la pestaña visible; al volver a la
  // pestaña se consulta enseguida.
  useEffect(() => {
    void load()
    const timer = setInterval(() => {
      if (document.visibilityState === 'visible') void load()
    }, REFRESH_MS)
    const onVisible = () => {
      if (document.visibilityState === 'visible') void load()
    }
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      clearInterval(timer)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [load])

  const problems = data?.services.filter((s) => s.status !== 'ok').length ?? 0

  return (
    <div className="mx-auto max-w-3xl px-4 py-6">
      <PageHeader
        icon={<Activity size={20} />}
        title="Estado del sistema"
        subtitle="Si cada servicio responde y cuánto tarda. Se actualiza cada 15 segundos."
        action={
          <Button variant="secondary" size="sm" onClick={() => void load()} disabled={loading} aria-label="Actualizar">
            <RefreshCw size={14} className={clsx(loading && 'animate-spin')} />
            <span className="hidden sm:inline">Actualizar</span>
          </Button>
        }
      />

      <div className="mt-5 flex flex-col gap-4">
        {error !== null && (
          <div className="flex flex-col gap-2">
            <ApiErrorNotice
              error={error}
              hint={data ? 'Lo de abajo es la última verificación que funcionó.' : 'No pudimos consultar el estado de los servicios.'}
            />
            {!data && (
              <Button variant="secondary" className="self-start" onClick={() => void load()} disabled={loading}>
                <RefreshCw size={16} />
                Reintentar
              </Button>
            )}
          </div>
        )}

        {data && (
          <>
            <Summary problems={problems} checkedAt={data.checkedAt} />

            <ul className="grid gap-3 sm:grid-cols-2">
              {data.services.map((s) => (
                <li key={s.instance}>
                  <ServiceCard service={s} />
                </li>
              ))}
            </ul>

            <Card className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div className="min-w-0">
                <h3 className="font-medium text-ink">Métricas y alertas</h3>
                <p className="mt-0.5 text-sm text-muted">
                  Tráfico, errores, caché, colas de RabbitMQ y alertas, en el tablero de Grafana.
                </p>
                <p className="mt-1 text-xs text-subtle">Grafana pide su propio usuario y contraseña.</p>
              </div>
              <a
                href={data.grafanaUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex h-10 shrink-0 items-center justify-center gap-2 rounded-xl bg-accent px-4 text-sm font-medium text-white hover:opacity-90"
              >
                <ExternalLink size={16} />
                Abrir Grafana
              </a>
            </Card>
          </>
        )}

        {!data && error === null && <p className="text-sm text-muted">Consultando los servicios…</p>}
      </div>
    </div>
  )
}

function Summary({ problems, checkedAt }: { problems: number; checkedAt: string }) {
  const ago = useSecondsSince(checkedAt)
  const ok = problems === 0
  return (
    <Card className={clsx(ok ? 'border-success/30' : 'border-danger/30')}>
      <p className={clsx('text-lg font-semibold', ok ? 'text-success' : 'text-danger')}>
        {ok ? 'Todo funciona' : problems === 1 ? '1 servicio con problemas' : `${problems} servicios con problemas`}
      </p>
      <p className="mt-0.5 text-sm text-muted">Última verificación: {formatAgo(ago)}</p>
    </Card>
  )
}

function ServiceCard({ service: s }: { service: ServiceStatus }) {
  const health = HEALTH[s.status] ?? HEALTH.down
  return (
    <Card className="h-full">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <p className="truncate font-medium text-ink">{s.name}</p>
          {s.instance !== s.name && <p className="truncate text-xs text-subtle">{s.instance}</p>}
        </div>
        <Badge tone={health.tone} dotColor={health.dot} className="shrink-0">
          {health.label}
        </Badge>
      </div>
      <dl className="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-sm">
        <div className="flex gap-1">
          <dt className="text-muted">Respondió en</dt>
          <dd className="font-medium text-ink tabular-nums">{s.latencyMs} ms</dd>
        </div>
        {s.inRotation !== undefined && (
          <div>
            <dt className="sr-only">Balanceador</dt>
            <dd className={clsx('font-medium', s.inRotation ? 'text-success' : 'text-danger')}>
              {s.inRotation ? 'En la rotación' : 'Fuera de la rotación'}
            </dd>
          </div>
        )}
      </dl>
      {s.detail && <p className="mt-2 text-sm text-muted">{sentence(s.detail)}</p>}
    </Card>
  )
}

/** Segundos desde una fecha ISO, actualizados cada segundo. */
function useSecondsSince(iso: string): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [])
  return Math.max(0, Math.round((now - new Date(iso).getTime()) / 1000))
}

function formatAgo(seconds: number): string {
  if (seconds < 5) return 'recién'
  if (seconds < 60) return `hace ${seconds} s`
  const minutes = Math.floor(seconds / 60)
  return minutes === 1 ? 'hace 1 minuto' : `hace ${minutes} minutos`
}

/** "la base no responde" → "La base no responde." */
function sentence(text: string): string {
  const t = text.trim()
  return t.charAt(0).toUpperCase() + t.slice(1) + (/[.!?]$/.test(t) ? '' : '.')
}
