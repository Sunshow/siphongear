import { http } from './http'

export const api = {
  login(username: string, password: string) {
    return http.post('/auth/login', { username, password }).then(r => r.data)
  },
  me() { return http.get('/auth/me').then(r => r.data) },
  changePassword(old_password: string, new_password: string) {
    return http.post('/auth/password', { old_password, new_password }).then(r => r.data)
  },
  registry() { return http.get('/registry/steps').then(r => r.data) },
  templates: {
    list() { return http.get('/templates').then(r => r.data) },
    get(name: string) { return http.get(`/templates/${encodeURIComponent(name)}`).then(r => r.data) },
    create(body: any) { return http.post('/templates', body).then(r => r.data) },
    update(name: string, body: any) { return http.put(`/templates/${encodeURIComponent(name)}`, body).then(r => r.data) },
    remove(name: string) { return http.delete(`/templates/${encodeURIComponent(name)}`).then(r => r.data) },
    import(body: { templates: any[]; on_conflict: 'skip' | 'overwrite' }) {
      return http.post('/templates/import', body).then(r => r.data)
    },
    exportAll(names?: string[]) {
      const params = names && names.length ? { names: names.join(',') } : {}
      return http.get('/templates/export', { params }).then(r => r.data)
    }
  },
  dashboard() { return http.get('/dashboard').then(r => r.data) },

  sites: {
    list() { return http.get('/sites').then(r => r.data) },
    get(id: number) { return http.get(`/sites/${id}`).then(r => r.data) },
    create(b: any) { return http.post('/sites', b).then(r => r.data) },
    update(id: number, b: any, propagateBaseURL = false) {
      return http.put(`/sites/${id}`, b, {
        params: propagateBaseURL ? { propagate_base_url: 1 } : {}
      }).then(r => r.data)
    },
    remove(id: number) { return http.delete(`/sites/${id}`).then(r => r.data) }
  },

  credentials: {
    list(siteId?: number) {
      return http.get('/credentials', { params: siteId ? { site_id: siteId } : {} }).then(r => r.data)
    },
    get(id: number) { return http.get(`/credentials/${id}`).then(r => r.data) },
    create(b: any) { return http.post('/credentials', b).then(r => r.data) },
    update(id: number, b: any) { return http.put(`/credentials/${id}`, b).then(r => r.data) },
    remove(id: number) { return http.delete(`/credentials/${id}`).then(r => r.data) }
  },

  collectors: {
    list(siteId?: number) {
      return http.get('/collectors', { params: siteId ? { site_id: siteId } : {} }).then(r => r.data)
    },
    get(id: number) { return http.get(`/collectors/${id}`).then(r => r.data) },
    create(b: any) { return http.post('/collectors', b).then(r => r.data) },
    update(id: number, b: any) { return http.put(`/collectors/${id}`, b).then(r => r.data) },
    remove(id: number) { return http.delete(`/collectors/${id}`).then(r => r.data) },
    run(id: number, params: any = {}) { return http.post(`/collectors/${id}/run`, { params }).then(r => r.data) },
    dryrun(id: number, params: any = {}) { return http.post(`/collectors/${id}/dryrun`, { params }).then(r => r.data) },
    push(
      id: number,
      body: any,
      opts: { dry_run?: boolean; raw?: boolean; contentType?: string } = {}
    ) {
      const params: Record<string, any> = {}
      if (opts.dry_run) params.dry_run = 1
      if (opts.raw) params.raw = 1
      const headers: Record<string, string> = {}
      if (opts.contentType) headers['Content-Type'] = opts.contentType
      return http.post(`/collectors/${id}/push`, body, { params, headers }).then(r => r.data)
    },
    runs(id: number, limit = 50) { return http.get(`/collectors/${id}/runs`, { params: { limit } }).then(r => r.data) },
    history(id: number, params: { limit?: number; offset?: number; from?: string; to?: string; indicator_id?: number } = {}) {
      return http.get(`/collectors/${id}/runs`, { params }).then(r => ({
        runs: r.data,
        total: Number(r.headers['x-total-count'] || 0)
      }))
    },
    datapoints(id: number, params: any = {}) { return http.get(`/collectors/${id}/datapoints`, { params }).then(r => r.data) }
  },

  indicators: {
    list(collectorId: number) { return http.get(`/collectors/${collectorId}/indicators`).then(r => r.data) },
    create(collectorId: number, b: any) { return http.post(`/collectors/${collectorId}/indicators`, b).then(r => r.data) },
    update(id: number, b: any) { return http.put(`/indicators/${id}`, b).then(r => r.data) },
    remove(id: number) { return http.delete(`/indicators/${id}`).then(r => r.data) }
  },

  sessions: {
    list(collectorId?: number) {
      return http.get('/sessions', { params: collectorId ? { collector_id: collectorId } : {} }).then(r => r.data)
    },
    remove(id: number) { return http.delete(`/sessions/${id}`).then(r => r.data) },
    clearCollector(collectorId: number) { return http.delete(`/collectors/${collectorId}/sessions`).then(r => r.data) }
  },

  runs: {
    get(id: number) { return http.get(`/runs/${id}`).then(r => r.data) }
  },

  rules: {
    list(indicatorId?: number) {
      return http.get('/rules', { params: indicatorId ? { indicator_id: indicatorId } : {} }).then(r => r.data)
    },
    get(id: number) { return http.get(`/rules/${id}`).then(r => r.data) },
    create(b: any) { return http.post('/rules', b).then(r => r.data) },
    update(id: number, b: any) { return http.put(`/rules/${id}`, b).then(r => r.data) },
    remove(id: number) { return http.delete(`/rules/${id}`).then(r => r.data) },
    previewNotify(b: any) { return http.post('/rules/preview-notify', b).then(r => r.data) }
  },

  notify: {
    types() { return http.get('/notify/types').then(r => r.data) },
    channels: {
      list(type?: string) {
        return http.get('/notify/channels', { params: type ? { type } : {} }).then(r => r.data)
      },
      get(id: number) { return http.get(`/notify/channels/${id}`).then(r => r.data) },
      create(b: any) { return http.post('/notify/channels', b).then(r => r.data) },
      update(id: number, b: any) { return http.put(`/notify/channels/${id}`, b).then(r => r.data) },
      remove(id: number) { return http.delete(`/notify/channels/${id}`).then(r => r.data) },
      test(id: number, b: any = {}) { return http.post(`/notify/channels/${id}/test`, b).then(r => r.data) }
    },
    logs(params: any = {}) { return http.get('/notify/logs', { params }).then(r => r.data) }
  },

  apiKeys: {
    list() { return http.get('/api-keys').then(r => r.data) },
    create(b: { name: string; scopes?: string[]; allowed_collector_ids?: number[]; notes?: string }) {
      return http.post('/api-keys', b).then(r => r.data)
    },
    update(id: number, b: { name: string; enabled: boolean; scopes?: string[]; allowed_collector_ids?: number[]; notes?: string }) {
      return http.put(`/api-keys/${id}`, b).then(r => r.data)
    },
    remove(id: number) { return http.delete(`/api-keys/${id}`).then(r => r.data) },
    rotate(id: number) { return http.post(`/api-keys/${id}/rotate`).then(r => r.data) }
  }
}
