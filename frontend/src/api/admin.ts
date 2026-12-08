import { request } from './client'
import type { SystemStatus } from './types'

// Endpoints del api-gateway sólo para admins (401 sin sesión, 403 FORBIDDEN para
// un estudiante).

export const adminApi = {
  /**
   * Estado de cada servicio e instancia. El gateway responde 200 aunque haya
   * servicios caídos: el estado de cada uno viene en services.
   */
  status: () => request<SystemStatus>('/admin/status'),
}
