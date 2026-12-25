import { useEffect, useState } from 'react'
import { Trash2 } from 'lucide-react'
import { Project, VPSNode } from '../../types'
import { apiFetch } from '../../lib/api'
import { ConfirmModal } from '../ConfirmModal'
import { btnDanger, btnPrimary, btnSecondary, cardCls, Field, Notice, Spinner, Tone } from '../ui'
import { ProjectFields, toBody, valuesOf } from './ProjectForm'

interface SettingsPanelProps {
  project: Project
  nodes: VPSNode[]
  canManage: boolean
  onChanged: () => Promise<void>
  onDeleted: () => Promise<void>
}

export function SettingsPanel({ project, nodes, canManage, onChanged, onDeleted }: SettingsPanelProps) {
  const [values, setValues] = useState(() => valuesOf(project))
  const [manifest, setManifest] = useState(() => JSON.stringify(project.manifest || {}, null, 2))
  const [busy, setBusy] = useState('')
  const [msg, setMsg] = useState<{ tone: Tone; text: string } | null>(null)
  const [deleting, setDeleting] = useState(false)

  // Only another project resets the form, so a background refresh never throws away typing.
  useEffect(() => {
    setValues(valuesOf(project))
    setManifest(JSON.stringify(project.manifest || {}, null, 2))
    setMsg(null)
  }, [project.id])

  const run = async (what: string, fn: () => Promise<Project>, done: string) => {
    setBusy(what)
    setMsg(null)
    try {
      const saved = await fn()
      setValues(valuesOf(saved))
      setManifest(JSON.stringify(saved.manifest || {}, null, 2))
      await onChanged()
      setMsg({ tone: 'ok', text: done })
    } catch (err: any) {
      setMsg({ tone: 'error', text: err instanceof SyntaxError ? `This is not valid JSON: ${err.message}` : err.message })
    } finally {
      setBusy('')
    }
  }

  return (
    <div className="space-y-4">
      {msg && (
        <Notice tone={msg.tone} onClose={() => setMsg(null)}>
          {msg.text}
        </Notice>
      )}
      <form
        onSubmit={(e) => {
          e.preventDefault()
          void run('save', async () => (await apiFetch<{ project: Project }>(`/api/v1/projects/${project.id}`, { method: 'PATCH', body: JSON.stringify(toBody(values)) })).project, 'Saved.')
        }}
        className={`${cardCls} space-y-4`}
      >
        <h3 className="text-base font-semibold">Project</h3>
        <ProjectFields values={values} nodes={nodes} onChange={setValues} />
        <button type="submit" disabled={busy !== ''} className={btnPrimary}>
          {busy === 'save' && <Spinner />} Save
        </button>
      </form>

      <details className={cardCls}>
        <summary className="flex cursor-pointer items-center text-base font-semibold">Import from nodos.json</summary>
        <form
          onSubmit={(e) => {
            e.preventDefault()
            void run(
              'manifest',
              async () => (await apiFetch<{ project: Project }>(`/api/v1/projects/${project.id}/sync-manifest`, { method: 'POST', body: JSON.stringify(JSON.parse(manifest)) })).project,
              'The settings now match the file.'
            )
          }}
          className="mt-2 space-y-3"
        >
          <Field label="Contents of nodos.json" hint="Overwrites the name, repository, servers, containers and Compose path above.">
            {(id) => (
              <textarea
                id={id}
                rows={12}
                spellCheck={false}
                value={manifest}
                onChange={(e) => setManifest(e.target.value)}
                className="w-full rounded-[12px] border border-hairline bg-surface-outer p-3 font-mono text-xs text-ink-primary"
              />
            )}
          </Field>
          <button type="submit" disabled={busy !== ''} className={btnSecondary}>
            {busy === 'manifest' && <Spinner />} Check and import
          </button>
        </form>
      </details>

      {canManage && (
        <section className={`${cardCls} flex flex-wrap items-center justify-between gap-3`}>
          <div className="min-w-0 flex-1 basis-60">
            <h3 className="text-base font-semibold">Delete this project</h3>
            <p className="text-sm text-ink-secondary">Its secrets, audit history and deploy history go with it. Containers on the server keep running.</p>
          </div>
          <button type="button" onClick={() => setDeleting(true)} className={btnDanger}>
            <Trash2 className="h-4 w-4" aria-hidden="true" /> Delete project
          </button>
        </section>
      )}
      <ConfirmModal
        open={deleting}
        title={`Delete ${project.name}`}
        description="Its secrets, audit history and deploy history are deleted for good. Containers on the server keep running."
        confirmWord={project.name}
        confirmLabel="Delete project"
        onCancel={() => setDeleting(false)}
        onConfirm={async () => {
          await apiFetch(`/api/v1/projects/${project.id}`, { method: 'DELETE' })
          setDeleting(false)
          await onDeleted()
        }}
      />
    </div>
  )
}
