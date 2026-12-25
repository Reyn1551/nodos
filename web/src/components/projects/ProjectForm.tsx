import { useState } from 'react'
import { Project, VPSNode } from '../../types'
import { apiFetch } from '../../lib/api'
import { btnPrimary, btnSecondary, CodeBlock, Field, inputCls, Modal, Notice, Spinner } from '../ui'

export interface ProjectFormValues {
  name: string
  project_type: 'vps' | 'static'
  app_url: string
  repo_url: string
  node_id: string
  compose_path: string
  containers: string
}

export function valuesOf(p?: Project): ProjectFormValues {
  return {
    name: p?.name || '',
    project_type: p?.project_type === 'static' ? 'static' : 'vps',
    app_url: p?.app_url || '',
    repo_url: p?.repo_url || '',
    node_id: p?.node_ids?.[0] || '',
    compose_path: p?.compose_path || '',
    containers: (p?.containers || []).join(', '),
  }
}

export function toBody(v: ProjectFormValues) {
  const isStatic = v.project_type === 'static'
  return {
    name: v.name.trim(),
    project_type: v.project_type,
    app_url: v.app_url.trim(),
    repo_url: v.repo_url.trim(),
    compose_path: isStatic ? '' : v.compose_path.trim(),
    node_ids: isStatic || !v.node_id ? [] : [v.node_id],
    containers: isStatic
      ? []
      : v.containers
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean),
  }
}

/** The fields shared by "Register a project" and a project's settings. */
export function ProjectFields({ values: v, nodes, onChange }: { values: ProjectFormValues; nodes: VPSNode[]; onChange: (v: ProjectFormValues) => void }) {
  const set = (k: keyof ProjectFormValues) => (e: React.ChangeEvent<HTMLInputElement | HTMLSelectElement>) => onChange({ ...v, [k]: e.target.value })
  return (
    <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
      <Field label="Name">{(id) => <input id={id} data-autofocus required maxLength={120} value={v.name} onChange={set('name')} placeholder="Online shop" className={inputCls} />}</Field>
      <Field label="Runs on">
        {(id) => (
          <select id={id} value={v.project_type} onChange={set('project_type')} className={inputCls}>
            <option value="vps">My VPS (Docker)</option>
            <option value="static">Static hosting or edge</option>
          </select>
        )}
      </Field>
      <Field label="Live address" hint="Checked for uptime, HTTPS and leaked files.">
        {(id) => <input id={id} type="url" value={v.app_url} onChange={set('app_url')} placeholder="https://app.example.com" className={inputCls} />}
      </Field>
      <Field label="Git repository">{(id) => <input id={id} value={v.repo_url} onChange={set('repo_url')} placeholder="https://github.com/user/repo" className={inputCls} />}</Field>
      {v.project_type === 'vps' && (
        <>
          <Field label="Server">
            {(id) => (
              <select id={id} value={v.node_id} onChange={set('node_id')} className={inputCls}>
                <option value="">Not set</option>
                {nodes.map((n) => (
                  <option key={n.id} value={n.id}>
                    {n.name} ({n.hostname})
                  </option>
                ))}
              </select>
            )}
          </Field>
          <Field label="Compose file on the server" hint="Needed to deploy from Nodos.">
            {(id) => <input id={id} value={v.compose_path} onChange={set('compose_path')} placeholder="/opt/shop/docker-compose.yml" className={`${inputCls} font-mono`} />}
          </Field>
          <div className="sm:col-span-2">
            <Field label="Container names, separated by commas" hint="Leave it empty to let Nodos match them by name.">
              {(id) => <input id={id} value={v.containers} onChange={set('containers')} placeholder="shop-web, shop-worker" className={`${inputCls} font-mono`} />}
            </Field>
          </div>
        </>
      )}
    </div>
  )
}

export function CreateProjectModal({ nodes, onClose, onCreated }: { nodes: VPSNode[]; onClose: () => void; onCreated: (id: string) => void | Promise<void> }) {
  const [values, setValues] = useState(valuesOf())
  const [ingestKey, setIngestKey] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const res = await apiFetch<{ project: Project; ingest_key: string }>('/api/v1/projects', { method: 'POST', body: JSON.stringify(toBody(values)) })
      setIngestKey(res.ingest_key)
      await onCreated(res.project.id)
    } catch (err: any) {
      setError(err.message)
    } finally {
      setBusy(false)
    }
  }

  if (ingestKey) {
    return (
      <Modal wide title={`${values.name} is registered`} description="This is the key its SDK uses to send errors and traffic. It is shown only once." onClose={onClose}>
        <div className="space-y-4">
          <CodeBlock label="Ingest key" text={`NODOS_INGEST_KEY=${ingestKey}`} />
          <div className="flex justify-end">
            <button onClick={onClose} className={btnPrimary}>
              I saved the key
            </button>
          </div>
        </div>
      </Modal>
    )
  }

  return (
    <Modal wide title="Register a project" onClose={() => !busy && onClose()}>
      <form onSubmit={submit} className="space-y-5">
        <ProjectFields values={values} nodes={nodes} onChange={setValues} />
        {error && <Notice tone="error">{error}</Notice>}
        <div className="flex flex-wrap justify-end gap-2">
          <button type="button" onClick={onClose} disabled={busy} className={btnSecondary}>
            Cancel
          </button>
          <button type="submit" disabled={busy} className={btnPrimary}>
            {busy && <Spinner />} Register
          </button>
        </div>
      </form>
    </Modal>
  )
}
