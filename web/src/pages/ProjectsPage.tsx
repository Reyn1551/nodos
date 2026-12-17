import { useEffect, useState } from 'react'
import {
  FolderGit2,
  KeyRound,
  Rocket,
  Eye,
  EyeOff,
  Plus,
  RotateCcw,
  ShieldAlert,
  ShieldCheck,
  AlertTriangle,
  CheckCircle2,
  RefreshCw,
  ExternalLink,
  Trash2,
  Save,
  Radar,
  Link2,
  Unlink,
  Wrench,
  Database,
  Activity,
  Download,
} from 'lucide-react'
import {
  APIEndpoint,
  APIMetricAggregate,
  ContainerRecord,
  DatabaseRecord,
  DBBackup,
  Deployment,
  ErrorGroup,
  Project,
  ProjectAuditReport,
  SecretEntry,
  VPSNode,
} from '../types'
import { apiFetch, formatBytes, timeAgo } from '../lib/api'
import { StatusBadge } from '../components/Charts'
import { TerminalPanel } from '../components/TerminalPanel'
import { ConfirmModal } from '../components/ConfirmModal'

interface ProjectsPageProps {
  projects: Project[]
  nodes: VPSNode[]
  onRefresh: () => void
}

interface ProjectDetailPayload {
  project: Project
  deployments: Deployment[]
  api_metrics?: APIMetricAggregate[]
  errors?: ErrorGroup[]
  containers?: ContainerRecord[]
  endpoints?: APIEndpoint[]
  databases?: DatabaseRecord[]
  audit?: ProjectAuditReport | null
}

export function ProjectsPage({ projects, nodes, onRefresh }: ProjectsPageProps) {
  const [selectedId, setSelectedId] = useState<string>(projects[0]?.id || '')
  const [detail, setDetail] = useState<ProjectDetailPayload | null>(null)
  const [secrets, setSecrets] = useState<SecretEntry[]>([])
  const [revealSecrets, setRevealSecrets] = useState(false)
  const [tab, setTab] = useState<'health' | 'topology' | 'deploy' | 'secrets' | 'sdk'>('health')

  // Create modal state
  const [showCreate, setShowCreate] = useState(false)
  const [newName, setNewName] = useState('')
  const [newProjectType, setNewProjectType] = useState<'vps' | 'static'>('vps')
  const [newRepo, setNewRepo] = useState('')
  const [newAppURL, setNewAppURL] = useState('')
  const [newComposePath, setNewComposePath] = useState('')
  const [newNode, setNewNode] = useState('')
  const [newContainers, setNewContainers] = useState('')
  const [createdKey, setCreatedKey] = useState('')

  // Project settings edit state
  const [editProjectType, setEditProjectType] = useState<'vps' | 'static'>('vps')
  const [editAppURL, setEditAppURL] = useState('')
  const [editRepoURL, setEditRepoURL] = useState('')
  const [editComposePath, setEditComposePath] = useState('')
  const [editContainers, setEditContainers] = useState('')
  const [editNodeId, setEditNodeId] = useState('')
  const [savingSettings, setSavingSettings] = useState(false)
  const [settingsMsg, setSettingsMsg] = useState('')
  const [confirmDelete, setConfirmDelete] = useState(false)

  // Audit & auto-discovery state
  const [auditing, setAuditing] = useState(false)
  const [discovering, setDiscovering] = useState(false)
  const [discoverMsg, setDiscoverMsg] = useState('')
  const [linkingDocker, setLinkingDocker] = useState(false)
  const [dockerLinkMsg, setDockerLinkMsg] = useState('')
  const [discoveringDB, setDiscoveringDB] = useState(false)
  const [dbActionMsg, setDbActionMsg] = useState('')
  const [checkingDBId, setCheckingDBId] = useState('')
  const [backingUpDBId, setBackingUpDBId] = useState('')
  const [expandedDBId, setExpandedDBId] = useState('')
  const [dbBackups, setDbBackups] = useState<Record<string, DBBackup[]>>({})
  const [restoreTarget, setRestoreTarget] = useState<{ db: DatabaseRecord; backup: DBBackup } | null>(null)

  // Secret form
  const [secKey, setSecKey] = useState('')
  const [secVal, setSecVal] = useState('')

  // Deploy form
  const [commitInput, setCommitInput] = useState('')
  const [deployLog, setDeployLog] = useState('')

  // Manifest sync
  const [manifestText, setManifestText] = useState('')
  const [syncMsg, setSyncMsg] = useState('')
  const [actionErr, setActionErr] = useState('')

  useEffect(() => {
    if ((!selectedId || !projects.some((p) => p.id === selectedId)) && projects.length > 0) {
      setSelectedId(projects[0].id)
    } else if (projects.length === 0) {
      setSelectedId('')
      setDetail(null)
    }
  }, [projects, selectedId])

  const loadDetail = async (pid: string, reveal = revealSecrets) => {
    if (!pid) return
    const res = await apiFetch<ProjectDetailPayload>(`/api/v1/projects/${pid}`)
    setDetail(res)
    setManifestText(JSON.stringify(res.project.manifest || {}, null, 2))
    setEditProjectType(res.project.project_type === 'static' ? 'static' : 'vps')
    setEditAppURL(res.project.app_url || '')
    setEditRepoURL(res.project.repo_url || '')
    setEditComposePath(res.project.compose_path || '')
    setEditContainers((res.project.containers || []).join(', '))
    setEditNodeId(res.project.node_ids?.[0] || '')
    setConfirmDelete(false)

    const sRes = await apiFetch<{ items: SecretEntry[] }>(
      `/api/v1/projects/${pid}/secrets${reveal ? '?reveal=1' : ''}`
    )
    setSecrets(sRes.items || [])
  }

  useEffect(() => {
    if (selectedId) {
      setDiscoverMsg('')
      setDockerLinkMsg('')
      setDbActionMsg('')
      setExpandedDBId('')
      setSettingsMsg('')
      loadDetail(selectedId, revealSecrets).catch(() => {})
    }
  }, [selectedId, revealSecrets])

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault()
    setActionErr('')
    const containers = newContainers
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean)
    try {
      const res = await apiFetch<{ project: Project; ingest_key: string }>('/api/v1/projects', {
        method: 'POST',
        body: JSON.stringify({
          name: newName,
          project_type: newProjectType,
          repo_url: newRepo,
          app_url: newAppURL,
          compose_path: newProjectType === 'static' ? '' : newComposePath,
          node_ids: newProjectType === 'static' || !newNode ? [] : [newNode],
          containers: newProjectType === 'static' ? [] : containers,
        }),
      })
      setCreatedKey(res.ingest_key)
      setSelectedId(res.project.id)
      setNewName('')
      setNewRepo('')
      setNewAppURL('')
      setNewComposePath('')
      setNewContainers('')
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || 'Failed to register project')
    }
  }

  const handleRunAudit = async () => {
    if (!detail) return
    setActionErr('')
    setAuditing(true)
    try {
      const report = await apiFetch<ProjectAuditReport>(
        `/api/v1/projects/${detail.project.id}/audit`,
        { method: 'POST' }
      )
      setDetail((prev) => (prev ? { ...prev, audit: report } : prev))
      await loadDetail(detail.project.id)
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || 'Failed to run project audit')
    } finally {
      setAuditing(false)
    }
  }

  const handleDiscoverAPIs = async () => {
    if (!detail) return
    setActionErr('')
    setDiscoverMsg('')
    setDiscovering(true)
    try {
      const res = await apiFetch<{
        added_count: number
        existing_count: number
        total_count: number
        sources?: string[]
        endpoints?: APIEndpoint[]
      }>(`/api/v1/projects/${detail.project.id}/discover-apis`, { method: 'POST' })
      const srcNote = res.sources && res.sources.length > 0 ? ` (${res.sources.join(', ')})` : ''
      setDiscoverMsg(`Auto-detected ${res.added_count} new endpoint(s)${srcNote} · ${res.total_count} monitored.`)
      await loadDetail(detail.project.id)
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || 'Failed to auto-detect project APIs')
    } finally {
      setDiscovering(false)
    }
  }

  const handleRemoveEndpoint = async (epId: string) => {
    if (!detail) return
    setActionErr('')
    try {
      await apiFetch(`/api/v1/apis/${epId}`, { method: 'DELETE' })
      await loadDetail(detail.project.id)
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || 'Failed to remove endpoint')
    }
  }

  const handleAutoLinkDocker = async () => {
    if (!detail) return
    setActionErr('')
    setDockerLinkMsg('')
    setLinkingDocker(true)
    try {
      const res = await apiFetch<{
        linked_count: number
        existing_count: number
        total_count: number
      }>(`/api/v1/projects/${detail.project.id}/auto-link-docker`, { method: 'POST' })
      setDockerLinkMsg(
        `Auto-linked ${res.linked_count} container(s) · ${res.total_count} connected.`
      )
      await loadDetail(detail.project.id)
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || 'Failed to auto-link project containers')
    } finally {
      setLinkingDocker(false)
    }
  }

  const handleUnlinkContainer = async (containerRowId: string) => {
    if (!detail) return
    setActionErr('')
    try {
      await apiFetch(`/api/v1/docker/containers/${containerRowId}/project`, {
        method: 'PATCH',
        body: JSON.stringify({ project_id: '' }),
      })
      await loadDetail(detail.project.id)
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || 'Failed to unlink container')
    }
  }

  const handleDiscoverDatabases = async () => {
    if (!detail) return
    setActionErr('')
    setDbActionMsg('')
    setDiscoveringDB(true)
    try {
      const res = await apiFetch<{
        added_count: number
        existing_count: number
        total_count: number
      }>(`/api/v1/projects/${detail.project.id}/discover-databases`, { method: 'POST' })
      setDbActionMsg(
        `Auto-detected ${res.added_count} new database(s) · ${res.total_count} monitored.`
      )
      await loadDetail(detail.project.id)
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || 'Failed to auto-detect project databases')
    } finally {
      setDiscoveringDB(false)
    }
  }

  const handleCheckDBHealth = async (db: DatabaseRecord) => {
    if (!detail) return
    setActionErr('')
    setDbActionMsg('')
    setCheckingDBId(db.id)
    try {
      const res = await apiFetch<{ database: DatabaseRecord; health?: { detail?: string; status?: string } }>(
        `/api/v1/databases/${db.id}/health`,
        { method: 'POST' }
      )
      setDbActionMsg(`${db.name}: ${res.health?.detail || res.database.status}`)
      await loadDetail(detail.project.id)
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || `Health check failed for ${db.name}`)
    } finally {
      setCheckingDBId('')
    }
  }

  const loadDBBackups = async (dbId: string) => {
    const res = await apiFetch<{ items: DBBackup[] }>(`/api/v1/databases/${dbId}/backups`)
    setDbBackups((prev) => ({ ...prev, [dbId]: res.items || [] }))
  }

  const handleBackupDB = async (db: DatabaseRecord) => {
    if (!detail) return
    setActionErr('')
    setDbActionMsg('')
    setBackingUpDBId(db.id)
    try {
      const res = await apiFetch<{ backup?: DBBackup; response?: { error?: string } }>(
        `/api/v1/databases/${db.id}/backups`,
        { method: 'POST' }
      )
      if (res.backup?.status === 'failed') {
        setActionErr(res.backup.error_msg || `Backup failed for ${db.name}`)
      } else {
        setDbActionMsg(`Encrypted snapshot created for ${db.name}.`)
      }
      setExpandedDBId(db.id)
      await loadDBBackups(db.id)
      await loadDetail(detail.project.id)
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || `Backup failed for ${db.name}`)
    } finally {
      setBackingUpDBId('')
    }
  }

  const toggleDBBackups = async (dbId: string) => {
    if (expandedDBId === dbId) {
      setExpandedDBId('')
      return
    }
    setExpandedDBId(dbId)
    try {
      await loadDBBackups(dbId)
    } catch (err: any) {
      setActionErr(err?.message || 'Failed to load backup snapshots')
    }
  }

  const handleRestoreDB = async () => {
    if (!detail || !restoreTarget) return
    setActionErr('')
    setDbActionMsg('')
    try {
      const res = await apiFetch<{ success?: boolean; stdout?: string; error?: string }>(
        `/api/v1/databases/${restoreTarget.db.id}/restore`,
        {
          method: 'POST',
          body: JSON.stringify({
            backup_path: restoreTarget.backup.file_path,
            confirm_name: restoreTarget.db.db_name,
          }),
        }
      )
      if (res.error) {
        setActionErr(res.error)
      } else {
        setDbActionMsg(`Rollback completed for ${restoreTarget.db.name} (${restoreTarget.db.db_name}).`)
      }
      await loadDetail(detail.project.id)
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || 'Failed to restore snapshot')
    } finally {
      setRestoreTarget(null)
    }
  }

  const handleSaveSettings = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!detail) return
    setActionErr('')
    setSettingsMsg('')
    setSavingSettings(true)
    try {
      const containers = editContainers
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean)
      await apiFetch(`/api/v1/projects/${detail.project.id}`, {
        method: 'PATCH',
        body: JSON.stringify({
          project_type: editProjectType,
          app_url: editAppURL.trim(),
          repo_url: editRepoURL.trim(),
          compose_path: editProjectType === 'static' ? '' : editComposePath.trim(),
          node_ids: editProjectType === 'static' || !editNodeId ? [] : [editNodeId],
          containers: editProjectType === 'static' ? [] : containers,
        }),
      })
      setSettingsMsg('Project settings saved.')
      await loadDetail(detail.project.id)
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || 'Failed to update project settings')
    } finally {
      setSavingSettings(false)
    }
  }

  const handleDeleteProject = async () => {
    if (!detail) return
    setActionErr('')
    try {
      await apiFetch(`/api/v1/projects/${detail.project.id}`, { method: 'DELETE' })
      setDetail(null)
      setSelectedId('')
      setConfirmDelete(false)
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || 'Failed to delete project')
    }
  }

  const handleDeploy = async (rollbackCommit?: string) => {
    if (!detail) return
    setActionErr('')
    try {
      const res = await apiFetch<{ deployment: Deployment }>(
        `/api/v1/projects/${detail.project.id}/deploy`,
        {
          method: 'POST',
          body: JSON.stringify({
            commit_sha: rollbackCommit || commitInput || undefined,
            rollback: !!rollbackCommit,
          }),
        }
      )
      setDeployLog(res.deployment.build_log)
      await loadDetail(detail.project.id)
      onRefresh()
    } catch (err: any) {
      setActionErr(err?.message || 'Deployment failed')
    }
  }

  const handleSaveSecret = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!detail || !secKey.trim()) return
    setActionErr('')
    try {
      await apiFetch(`/api/v1/projects/${detail.project.id}/secrets`, {
        method: 'PUT',
        body: JSON.stringify({
          environment: detail.project.environment,
          key_name: secKey.trim(),
          value: secVal,
        }),
      })
      setSecKey('')
      setSecVal('')
      await loadDetail(detail.project.id)
    } catch (err: any) {
      setActionErr(err?.message || 'Failed to save secret')
    }
  }

  const handleSyncManifest = async () => {
    if (!detail) return
    setSyncMsg('')
    try {
      const parsed = JSON.parse(manifestText)
      await apiFetch(`/api/v1/projects/${detail.project.id}/sync-manifest`, {
        method: 'POST',
        body: JSON.stringify(parsed),
      })
      setSyncMsg('Manifest nodos.json synced and validated.')
      await loadDetail(detail.project.id)
      onRefresh()
    } catch (err: any) {
      setSyncMsg('Error: ' + err.message)
    }
  }

  const audit = detail?.audit
  const issues = (audit?.checks || [])
    .filter((chk) => chk.status !== 'pass')
    .sort((a, b) => (a.status === 'fail' ? 0 : 1) - (b.status === 'fail' ? 0 : 1))

  const scrollToElement = (elId: string) => {
    setTab('health')
    setTimeout(() => {
      document.getElementById(elId)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
    }, 50)
  }

  const resolveIssueAction = (chkId: string): { label: string; onClick: () => void } | null => {
    if (chkId === 'container_health') {
      return { label: 'Auto-Link Docker', onClick: handleAutoLinkDocker }
    }
    if (chkId === 'synthetic_uptime') {
      return { label: 'Auto-Detect APIs', onClick: handleDiscoverAPIs }
    }
    if (chkId === 'db_backup') {
      if (!detail?.databases || detail.databases.length === 0) {
        return { label: 'Auto-Detect Databases', onClick: handleDiscoverDatabases }
      }
      return { label: 'Backup Database', onClick: () => scrollToElement('project-databases') }
    }
    if (chkId === 'deploy_hygiene') {
      return { label: 'Open Secrets Vault', onClick: () => setTab('secrets') }
    }
    if (chkId === 'runtime_errors') {
      return { label: 'SDK Snippets', onClick: () => setTab('sdk') }
    }
    if (chkId === 'live_url' || chkId === 'vps_health' || chkId === 'source_hygiene') {
      return { label: 'Edit Settings', onClick: () => scrollToElement('project-settings') }
    }
    return null
  }
  const scoreBadgeClass = (score?: number) => {
    if (!score) return 'bg-surface-tile text-ink-secondary'
    if (score >= 85) return 'bg-emerald/15 text-[#1b7a46]'
    if (score >= 65) return 'bg-amber/25 text-[#9a6700]'
    return 'bg-vermilion/15 text-vermilion'
  }

  const sdkOrigin = typeof window !== 'undefined' ? window.location.origin : 'https://your-nodos-host'

  return (
    <div className="space-y-6">
      {actionErr && !showCreate && (
        <div className="rounded-[16px] border border-red-200 bg-red-50 px-4 py-3 text-xs text-red-700">
          {actionErr}
        </div>
      )}
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-3xl font-medium tracking-tight text-ink-primary">
            Project Hub <span className="text-ink-display-muted">({projects.length})</span>
          </h1>
          <p className="text-sm text-ink-secondary">
            Production readiness audit, live .env/TLS security checks, runtime container health, Secrets Vault, and Git deploys.
          </p>
        </div>
        <button
          onClick={() => {
            setCreatedKey('')
            setActionErr('')
            setShowCreate(true)
          }}
          className="inline-flex items-center gap-1.5 rounded-[14px] bg-vermilion px-4 py-2 text-xs font-semibold text-white"
        >
          <Plus className="h-3.5 w-3.5" /> Register Project
        </button>
      </div>

      {/* Project list strip */}
      <div className="grid gap-4 md:grid-cols-3">
        {projects.map((p) => (
          <div
            key={p.id}
            onClick={() => setSelectedId(p.id)}
            className={`cursor-pointer rounded-[24px] border p-5 transition ${
              selectedId === p.id
                ? 'border-dark-base bg-canvas shadow-card-float'
                : 'border-hairline bg-canvas hover:border-ink-micro'
            }`}
          >
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0">
                <div className="truncate text-base font-semibold">{p.name}</div>
                <div className="truncate font-mono text-xs text-ink-micro">{p.app_url || p.id}</div>
              </div>
              <div className="flex shrink-0 items-center gap-1.5">
                {p.last_audit_at ? (
                  <span className={`rounded-full px-2.5 py-0.5 text-xs font-semibold ${scoreBadgeClass(p.health_score)}`}>
                    {p.health_score ?? 0}/100
                  </span>
                ) : null}
                <StatusBadge status={p.compliance_status} />
              </div>
            </div>
            <div className="mt-3 flex items-center gap-2 text-xs text-ink-secondary">
              <span className="rounded-full bg-surface-tile px-2.5 py-0.5">{p.environment}</span>
              {p.project_type === 'static' && (
                <span className="rounded-full bg-surface-tile px-2.5 py-0.5 font-medium text-ink-primary">
                  Static / Edge
                </span>
              )}
              <span className="font-mono">{p.active_commit.slice(0, 7) || 'init'}</span>
              <span className="ml-auto text-ink-micro">{timeAgo(p.last_heartbeat_at)}</span>
            </div>
          </div>
        ))}
      </div>

      {/* Project detail */}
      {detail && (
        <div className="min-w-0 rounded-[24px] border border-hairline bg-surface-outer p-4 sm:rounded-[32px] sm:p-6">
          <div className="flex flex-wrap items-center justify-between gap-4">
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2.5">
                <FolderGit2 className="h-5 w-5 text-vermilion" />
                <h2 className="text-2xl font-semibold">{detail.project.name}</h2>
                <StatusBadge status={detail.project.compliance_status} />
                {audit && (
                  <span className={`rounded-full px-3 py-0.5 text-xs font-semibold ${scoreBadgeClass(audit.score)}`}>
                    Health {audit.score}/100 ({audit.grade})
                  </span>
                )}
                {issues.length > 0 && (
                  <button
                    type="button"
                    onClick={() => scrollToElement('project-recommendations')}
                    className="rounded-full bg-amber/25 px-3 py-0.5 text-xs font-semibold text-[#9a6700] transition hover:bg-amber/40"
                  >
                    {issues.length} issue(s) to fix
                  </button>
                )}
              </div>
              <div className="mt-1 flex flex-wrap items-center gap-3 font-mono text-xs text-ink-secondary">
                <span>{detail.project.repo_url || 'No Git URL'}</span>
                <span>·</span>
                <span>Key prefix: {detail.project.ingest_key_prefix}</span>
                {detail.project.app_url && (
                  <>
                    <span>·</span>
                    <a
                      href={detail.project.app_url}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="inline-flex items-center gap-1 font-semibold text-vermilion hover:underline"
                    >
                      {detail.project.app_url}
                      <ExternalLink className="h-3 w-3" />
                    </a>
                  </>
                )}
              </div>
            </div>

            <div className="no-scrollbar flex max-w-full overflow-x-auto rounded-full bg-surface-tile p-1 text-xs font-medium">
              {(
                [
                  ['health', 'Health & Audit'],
                  ['topology', 'Topology & nodos.json'],
                  ['deploy', 'Deploy & Rollback'],
                  ['secrets', 'Secrets Vault'],
                  ['sdk', 'SDK Snippets'],
                ] as const
              ).map(([k, label]) => (
                <button
                  key={k}
                  onClick={() => setTab(k)}
                  className={`shrink-0 whitespace-nowrap rounded-full px-3.5 py-1.5 transition ${
                    tab === k
                      ? 'bg-canvas font-semibold text-ink-primary shadow-xs'
                      : 'text-ink-secondary hover:text-ink-primary'
                  }`}
                >
                  {label}
                </button>
              ))}
            </div>
          </div>

          {tab === 'health' && (
            <div className="mt-6 space-y-5">
              {/* Audit summary bar */}
              <div className="flex flex-wrap items-center justify-between gap-4 rounded-[24px] border border-hairline bg-canvas p-5">
                <div className="flex items-center gap-4">
                  <div className={`flex h-14 w-14 flex-col items-center justify-center rounded-[18px] font-semibold ${scoreBadgeClass(audit?.score)}`}>
                    <span className="text-xl leading-none">{audit ? audit.score : '--'}</span>
                    <span className="mt-0.5 text-[10px] uppercase tracking-wider">{audit ? `Grade ${audit.grade}` : 'Unchecked'}</span>
                  </div>
                  <div>
                    <div className="text-sm font-semibold text-ink-primary">
                      Production Readiness & Security Audit
                    </div>
                    <div className="mt-1 text-xs text-ink-secondary">
                      {audit ? (
                        <span>
                          {audit.summary.pass} passed · {audit.summary.warn} warnings · {audit.summary.fail} critical · Checked {timeAgo(audit.checked_at)}
                        </span>
                      ) : (
                        'Run an automated check to detect leaked .env/.git files, missing HTTPS/headers, container crashes, unbounded memory, and missing backups.'
                      )}
                    </div>
                  </div>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  {detail.project.project_type !== 'static' && (
                    <>
                      <button
                        onClick={handleAutoLinkDocker}
                        disabled={linkingDocker}
                        className="inline-flex items-center gap-2 rounded-[14px] border border-hairline bg-surface-outer px-4 py-2.5 text-xs font-semibold text-ink-primary transition hover:bg-surface-tile disabled:opacity-50"
                      >
                        <Link2 className={`h-3.5 w-3.5 text-vermilion ${linkingDocker ? 'animate-spin' : ''}`} />
                        {linkingDocker ? 'Linking...' : 'Auto-Link Docker'}
                      </button>
                      <button
                        onClick={handleDiscoverDatabases}
                        disabled={discoveringDB}
                        className="inline-flex items-center gap-2 rounded-[14px] border border-hairline bg-surface-outer px-4 py-2.5 text-xs font-semibold text-ink-primary transition hover:bg-surface-tile disabled:opacity-50"
                      >
                        <Database className={`h-3.5 w-3.5 text-vermilion ${discoveringDB ? 'animate-spin' : ''}`} />
                        {discoveringDB ? 'Scanning DBs...' : 'Auto-Detect DBs'}
                      </button>
                    </>
                  )}
                  <button
                    onClick={handleDiscoverAPIs}
                    disabled={discovering}
                    className="inline-flex items-center gap-2 rounded-[14px] border border-hairline bg-surface-outer px-4 py-2.5 text-xs font-semibold text-ink-primary transition hover:bg-surface-tile disabled:opacity-50"
                  >
                    <Radar className={`h-3.5 w-3.5 text-vermilion ${discovering ? 'animate-spin' : ''}`} />
                    {discovering ? 'Scanning...' : 'Auto-Detect APIs'}
                  </button>
                  <button
                    onClick={handleRunAudit}
                    disabled={auditing}
                    className="inline-flex items-center gap-2 rounded-[14px] bg-vermilion px-4 py-2.5 text-xs font-semibold text-white transition hover:brightness-110 disabled:opacity-50"
                  >
                    <RefreshCw className={`h-3.5 w-3.5 ${auditing ? 'animate-spin' : ''}`} />
                    {auditing ? 'Auditing...' : 'Run Health & Security Audit'}
                  </button>
                </div>
              </div>

              {discoverMsg && (
                <div className="rounded-[14px] bg-emerald/15 px-4 py-2.5 text-xs font-medium text-[#1b7a46]">
                  {discoverMsg}
                </div>
              )}
              {dockerLinkMsg && (
                <div className="rounded-[14px] bg-emerald/15 px-4 py-2.5 text-xs font-medium text-[#1b7a46]">
                  {dockerLinkMsg}
                </div>
              )}
              {dbActionMsg && (
                <div className="rounded-[14px] bg-emerald/15 px-4 py-2.5 text-xs font-medium text-[#1b7a46]">
                  {dbActionMsg}
                </div>
              )}

              {/* Audit checks grid */}
              {audit && audit.checks.length > 0 && (
                <div className="grid gap-3 md:grid-cols-2">
                  {audit.checks.map((chk) => {
                    const isFail = chk.status === 'fail'
                    const isWarn = chk.status === 'warn'
                    return (
                      <div
                        key={chk.id}
                        className={`rounded-[20px] border p-4 ${
                          isFail
                            ? 'border-vermilion/40 bg-canvas'
                            : isWarn
                            ? 'border-amber/60 bg-canvas'
                            : 'border-hairline bg-canvas'
                        }`}
                      >
                        <div className="flex items-start justify-between gap-2">
                          <div className="flex items-center gap-2">
                            {isFail ? (
                              <ShieldAlert className="h-4 w-4 shrink-0 text-vermilion" />
                            ) : isWarn ? (
                              <AlertTriangle className="h-4 w-4 shrink-0 text-[#9a6700]" />
                            ) : (
                              <CheckCircle2 className="h-4 w-4 shrink-0 text-[#1b7a46]" />
                            )}
                            <span className="text-sm font-semibold text-ink-primary">{chk.title}</span>
                          </div>
                          <span className="rounded-full bg-surface-tile px-2 py-0.5 text-[11px] font-medium text-ink-secondary">
                            {chk.category}
                          </span>
                        </div>
                        <p className="mt-2 text-xs leading-relaxed text-ink-secondary">{chk.detail}</p>
                        {chk.fix && (
                          <div className="mt-2.5 rounded-[12px] bg-surface-outer px-3 py-2 text-xs text-ink-primary">
                            <span className="font-semibold">Fix: </span>
                            {chk.fix}
                          </div>
                        )}
                      </div>
                    )
                  })}
                </div>
              )}

              {/* Issues & Fix Recommendations */}
              {audit && (
                <div
                  id="project-recommendations"
                  className="min-w-0 rounded-[24px] border border-hairline bg-canvas p-4 sm:p-5"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <Wrench className="h-4 w-4 text-vermilion" />
                      <h3 className="text-sm font-semibold text-ink-primary">
                        Issues & Fix Recommendations ({issues.length})
                      </h3>
                    </div>
                    <span className="text-xs text-ink-micro">
                      Prioritized by severity from the latest audit
                    </span>
                  </div>

                  {issues.length === 0 ? (
                    <div className="mt-3 flex items-center gap-2.5 rounded-[16px] bg-emerald/15 px-4 py-3 text-xs font-medium text-[#1b7a46]">
                      <CheckCircle2 className="h-4 w-4 shrink-0" />
                      All security, reliability, and maintenance checks passed. Zero critical or warning issues found.
                    </div>
                  ) : (
                    <div className="mt-3 space-y-3">
                      {issues.map((chk, idx) => {
                        const isFail = chk.status === 'fail'
                        const act = resolveIssueAction(chk.id)
                        return (
                          <div
                            key={chk.id}
                            className={`rounded-[18px] border p-4 text-xs ${
                              isFail
                                ? 'border-vermilion/40 bg-surface-outer'
                                : 'border-amber/60 bg-surface-outer'
                            }`}
                          >
                            <div className="flex flex-wrap items-start justify-between gap-2">
                              <div className="flex min-w-0 flex-wrap items-center gap-2">
                                <span className="flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-canvas font-mono text-[11px] font-semibold text-ink-primary">
                                  {idx + 1}
                                </span>
                                <span
                                  className={`rounded-full px-2.5 py-0.5 text-[11px] font-semibold ${
                                    isFail
                                      ? 'bg-vermilion/15 text-vermilion'
                                      : 'bg-amber/25 text-[#9a6700]'
                                  }`}
                                >
                                  {isFail ? 'Critical' : 'Warning'}
                                </span>
                                <span className="rounded-full bg-surface-tile px-2.5 py-0.5 text-[11px] font-medium text-ink-secondary">
                                  {chk.category}
                                </span>
                                <span className="font-semibold text-ink-primary">{chk.title}</span>
                              </div>
                              {act && (
                                <button
                                  type="button"
                                  onClick={act.onClick}
                                  className="shrink-0 rounded-[12px] border border-hairline bg-canvas px-3 py-1.5 text-[11px] font-semibold text-ink-primary transition hover:border-vermilion/40 hover:text-vermilion"
                                >
                                  {act.label}
                                </button>
                              )}
                            </div>

                            <div className="mt-2.5 space-y-1.5">
                              <p className="text-ink-secondary">
                                <span className="font-semibold text-ink-primary">Issue: </span>
                                {chk.detail}
                              </p>
                              {chk.fix && (
                                <p className="rounded-[12px] bg-canvas px-3 py-2 text-ink-primary">
                                  <span className="font-semibold">Recommended Fix: </span>
                                  {chk.fix}
                                </p>
                              )}
                            </div>
                          </div>
                        )
                      })}
                    </div>
                  )}
                </div>
              )}

              {/* Monitored Endpoints & Auto-Discovered Routes */}
              <div className="min-w-0 rounded-[24px] border border-hairline bg-canvas p-4 sm:p-5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <h3 className="text-sm font-semibold">
                      Monitored Endpoints & APIs ({detail.endpoints?.length || 0})
                    </h3>
                    <p className="text-xs text-ink-secondary">
                      Automatically discovered from App URL, OpenAPI specs, health probes, sitemap, and SDK routes.
                    </p>
                  </div>
                </div>
                <div className="mt-3 space-y-2">
                  {!detail.endpoints || detail.endpoints.length === 0 ? (
                    <p className="text-xs text-ink-secondary">
                      No endpoints tracked yet. Click <span className="font-semibold">Auto-Detect APIs</span> above to automatically discover and monitor routes for this project.
                    </p>
                  ) : (
                    detail.endpoints.map((ep) => (
                      <div
                        key={ep.id}
                        className="flex flex-col gap-2 rounded-[14px] bg-surface-outer px-3.5 py-2.5 text-xs sm:flex-row sm:items-center sm:justify-between"
                      >
                        <div className="min-w-0">
                          <div className="truncate font-semibold text-ink-primary">{ep.name}</div>
                          <div className="truncate font-mono text-[11px] text-ink-secondary">
                            {ep.method} {ep.url}
                          </div>
                        </div>
                        <div className="flex shrink-0 items-center gap-2 font-mono">
                          <StatusBadge status={ep.status} />
                          <span className="text-ink-secondary">{ep.last_status_code || '-'}</span>
                          <span className="text-ink-micro">{ep.last_latency_ms.toFixed(0)}ms</span>
                          <button
                            type="button"
                            onClick={() => handleRemoveEndpoint(ep.id)}
                            title="Remove endpoint"
                            className="rounded p-1 text-ink-micro hover:text-vermilion"
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </button>
                        </div>
                      </div>
                    ))
                  )}
                </div>
              </div>

              {/* Live linked containers & API/error summary (VPS/full-stack projects) */}
              {detail.project.project_type !== 'static' && (
                <div className="grid gap-5 lg:grid-cols-2">
                <div className="rounded-[24px] border border-hairline bg-canvas p-5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div>
                      <h3 className="text-sm font-semibold">Linked Containers ({detail.containers?.length || 0})</h3>
                      <span className="text-xs text-ink-micro">Matched by container name, image, or label</span>
                    </div>
                    <button
                      type="button"
                      onClick={handleAutoLinkDocker}
                      disabled={linkingDocker}
                      className="inline-flex items-center gap-1.5 rounded-[12px] border border-hairline bg-surface-outer px-3 py-1.5 text-xs font-medium text-ink-primary hover:bg-surface-tile disabled:opacity-50"
                    >
                      <Link2 className={`h-3.5 w-3.5 text-vermilion ${linkingDocker ? 'animate-spin' : ''}`} />
                      {linkingDocker ? 'Linking...' : 'Auto-Link Docker'}
                    </button>
                  </div>
                  <div className="mt-3 space-y-2">
                    {!detail.containers || detail.containers.length === 0 ? (
                      <p className="text-xs text-ink-secondary">
                        No active containers matched yet. Click Auto-Link Docker or map container names below so Nodos tracks crashes and memory limits.
                      </p>
                    ) : (
                      detail.containers.map((c) => (
                        <div
                          key={c.id}
                          className="flex flex-wrap items-center justify-between gap-2 rounded-[14px] bg-surface-outer px-3.5 py-2.5 text-xs"
                        >
                          <div className="min-w-0">
                            <div className="truncate font-mono font-semibold text-ink-primary">{c.name}</div>
                            <div className="truncate text-ink-micro">{c.image}</div>
                          </div>
                          <div className="flex items-center gap-2 font-mono">
                            <span>
                              {c.mem_used_mb.toFixed(0)}MB / {c.mem_limit_mb > 0 ? `${c.mem_limit_mb.toFixed(0)}MB` : 'unbounded'}
                            </span>
                            {c.restarts > 0 && (
                              <span className="rounded-full bg-amber/25 px-2 py-0.5 text-[#9a6700]">
                                {c.restarts} restarts
                              </span>
                            )}
                            <StatusBadge status={c.state} />
                            <button
                              type="button"
                              onClick={() => handleUnlinkContainer(c.id)}
                              title="Unlink container from project"
                              className="rounded p-1 text-ink-micro hover:text-vermilion"
                            >
                              <Unlink className="h-3.5 w-3.5" />
                            </button>
                          </div>
                        </div>
                      ))
                    )}
                  </div>
                </div>

                <div className="rounded-[24px] border border-hairline bg-canvas p-5">
                  <div className="flex items-center justify-between">
                    <h3 className="text-sm font-semibold">
                      Runtime API & Errors ({detail.errors?.length || 0} error groups)
                    </h3>
                    <ShieldCheck className="h-4 w-4 text-emerald" />
                  </div>
                  <div className="mt-3 space-y-2">
                    {detail.errors && detail.errors.length > 0 ? (
                      detail.errors.slice(0, 4).map((e) => (
                        <div key={e.id} className="rounded-[14px] bg-surface-outer px-3.5 py-2.5 text-xs">
                          <div className="flex items-center justify-between gap-2">
                            <span className="truncate font-semibold text-vermilion">{e.message}</span>
                            <span className="shrink-0 font-mono text-ink-micro">{e.count}x</span>
                          </div>
                          <div className="mt-0.5 font-mono text-ink-secondary">
                            {e.method} {e.route} · {timeAgo(e.last_seen_at)}
                          </div>
                        </div>
                      ))
                    ) : detail.api_metrics && detail.api_metrics.length > 0 ? (
                      detail.api_metrics.slice(0, 4).map((m, idx) => (
                        <div key={idx} className="flex items-center justify-between rounded-[14px] bg-surface-outer px-3.5 py-2.5 text-xs font-mono">
                          <span>
                            {m.method} {m.route}
                          </span>
                          <span className="text-ink-secondary">
                            {m.total_count} req · {m.err_5xx} 5xx · p95 {Math.round(m.max_p95_ms)}ms
                          </span>
                        </div>
                      ))
                    ) : (
                      <p className="text-xs text-ink-secondary">
                        No SDK telemetry received yet. Integrate the Go or TypeScript SDK snippet in the SDK tab to track live API latency and uncaught exceptions.
                      </p>
                    )}
                  </div>
                </div>
              </div>
              )}

              {/* Linked Databases, Live Health, Backup & Rollback */}
              {(detail.project.project_type !== 'static' || (detail.databases && detail.databases.length > 0)) && (
                <div
                  id="project-databases"
                  className="min-w-0 rounded-[24px] border border-hairline bg-canvas p-4 sm:p-5"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div>
                      <h3 className="text-sm font-semibold">
                        Linked Databases, Health & Backups ({detail.databases?.length || 0})
                      </h3>
                      <p className="text-xs text-ink-secondary">
                        Inspect live database connections, run encrypted backups, and roll back snapshots from this project.
                      </p>
                    </div>
                    <button
                      type="button"
                      onClick={handleDiscoverDatabases}
                      disabled={discoveringDB}
                      className="inline-flex items-center gap-1.5 rounded-[12px] border border-hairline bg-surface-outer px-3 py-1.5 text-xs font-medium text-ink-primary hover:bg-surface-tile disabled:opacity-50"
                    >
                      <Database className={`h-3.5 w-3.5 text-vermilion ${discoveringDB ? 'animate-spin' : ''}`} />
                      {discoveringDB ? 'Scanning...' : 'Auto-Detect DBs'}
                    </button>
                  </div>

                  <div className="mt-3 space-y-3">
                    {!detail.databases || detail.databases.length === 0 ? (
                      <p className="text-xs text-ink-secondary">
                        No databases linked yet. Click <span className="font-semibold">Auto-Detect DBs</span> to scan running Postgres, MySQL, MariaDB, Redis, or MongoDB containers on your VPS.
                      </p>
                    ) : (
                      detail.databases.map((db) => {
                        const snapshots = dbBackups[db.id] || []
                        const isExpanded = expandedDBId === db.id
                        return (
                          <div key={db.id} className="rounded-[18px] border border-hairline bg-surface-outer p-3.5 text-xs sm:p-4">
                            <div className="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
                              <div className="min-w-0">
                                <div className="flex flex-wrap items-center gap-2">
                                  <Database className="h-4 w-4 shrink-0 text-vermilion" />
                                  <span className="truncate text-sm font-semibold text-ink-primary">{db.name}</span>
                                  <span className="rounded-full bg-canvas px-2 py-0.5 font-mono text-[11px] font-medium text-ink-secondary">
                                    {db.engine}
                                  </span>
                                  <StatusBadge status={db.status} />
                                </div>
                                <div className="mt-1 truncate font-mono text-[11px] text-ink-secondary">
                                  {db.host} · db: {db.db_name} · node: {db.node_name || db.node_id}
                                </div>
                                <div className="mt-2 flex flex-wrap items-center gap-3 font-mono text-[11px] text-ink-primary">
                                  <span>
                                    Conns: {db.active_conns}/{db.max_conns}
                                  </span>
                                  <span>Size: {formatBytes(db.size_bytes)}</span>
                                  <span>Cache Hit: {db.cache_hit_ratio.toFixed(1)}%</span>
                                  <span className="text-ink-micro">Backup: {timeAgo(db.last_backup_at)}</span>
                                </div>
                              </div>

                              <div className="flex shrink-0 flex-wrap items-center gap-2">
                                <button
                                  type="button"
                                  onClick={() => handleCheckDBHealth(db)}
                                  disabled={checkingDBId === db.id}
                                  className="inline-flex items-center gap-1.5 rounded-[12px] border border-hairline bg-canvas px-3 py-1.5 font-semibold text-ink-primary hover:bg-surface-tile disabled:opacity-50"
                                >
                                  <Activity className={`h-3.5 w-3.5 text-emerald ${checkingDBId === db.id ? 'animate-spin' : ''}`} />
                                  {checkingDBId === db.id ? 'Checking...' : 'Check Health'}
                                </button>
                                <button
                                  type="button"
                                  onClick={() => handleBackupDB(db)}
                                  disabled={backingUpDBId === db.id}
                                  className="inline-flex items-center gap-1.5 rounded-[12px] bg-vermilion px-3 py-1.5 font-semibold text-white hover:brightness-110 disabled:opacity-50"
                                >
                                  <Download className="h-3.5 w-3.5" />
                                  {backingUpDBId === db.id ? 'Backing up...' : 'Backup Now'}
                                </button>
                                <button
                                  type="button"
                                  onClick={() => toggleDBBackups(db.id)}
                                  className="inline-flex items-center gap-1.5 rounded-[12px] border border-hairline bg-canvas px-3 py-1.5 font-medium text-ink-primary hover:bg-surface-tile"
                                >
                                  <RotateCcw className="h-3.5 w-3.5" />
                                  {isExpanded ? 'Hide Snapshots' : 'Snapshots / Rollback'}
                                </button>
                              </div>
                            </div>

                            {isExpanded && (
                              <div className="mt-3 space-y-2 border-t border-hairline pt-3">
                                {snapshots.length === 0 ? (
                                  <p className="text-ink-secondary">
                                    No snapshots recorded yet. Click <span className="font-semibold">Backup Now</span> to create an encrypted snapshot.
                                  </p>
                                ) : (
                                  snapshots.map((b) => (
                                    <div
                                      key={b.id}
                                      className="flex flex-wrap items-center justify-between gap-2 rounded-[12px] bg-canvas px-3 py-2"
                                    >
                                      <div className="min-w-0">
                                        <div className="flex items-center gap-2">
                                          <StatusBadge status={b.status} />
                                          <span className="truncate font-mono font-medium text-ink-primary">
                                            {b.file_path || b.id}
                                          </span>
                                        </div>
                                        <div className="mt-0.5 truncate font-mono text-[11px] text-ink-micro">
                                          {formatBytes(b.size_bytes)} · SHA-256: {b.checksum_sha256 ? b.checksum_sha256.slice(0, 16) + '...' : 'pending'} · {timeAgo(b.created_at)}
                                          {b.error_msg ? ` · ${b.error_msg}` : ''}
                                        </div>
                                      </div>
                                      {b.status === 'completed' && b.file_path && (
                                        <button
                                          type="button"
                                          onClick={() => setRestoreTarget({ db, backup: b })}
                                          className="inline-flex shrink-0 items-center gap-1 rounded-[10px] border border-vermilion/30 bg-vermilion/10 px-3 py-1 font-semibold text-vermilion hover:bg-vermilion hover:text-white"
                                        >
                                          <RotateCcw className="h-3 w-3" /> Rollback
                                        </button>
                                      )}
                                    </div>
                                  ))
                                )}
                              </div>
                            )}
                          </div>
                        )
                      })
                    )}
                  </div>
                </div>
              )}

              {/* Editable project settings + delete */}
              <form id="project-settings" onSubmit={handleSaveSettings} className="rounded-[24px] border border-hairline bg-canvas p-5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <h3 className="text-sm font-semibold">Project Target & Settings</h3>
                    <p className="text-xs text-ink-secondary">
                      Configure the public URL and host resources audited for this project.
                    </p>
                  </div>
                  <div className="flex items-center gap-2">
                    {!confirmDelete ? (
                      <button
                        type="button"
                        onClick={() => setConfirmDelete(true)}
                        className="inline-flex items-center gap-1 rounded-[12px] border border-hairline px-3 py-1.5 text-xs font-medium text-ink-secondary hover:border-vermilion/40 hover:text-vermilion"
                      >
                        <Trash2 className="h-3.5 w-3.5" /> Delete
                      </button>
                    ) : (
                      <div className="flex items-center gap-1.5">
                        <button
                          type="button"
                          onClick={handleDeleteProject}
                          className="rounded-[12px] bg-vermilion px-3 py-1.5 text-xs font-semibold text-white"
                        >
                          Confirm Delete
                        </button>
                        <button
                          type="button"
                          onClick={() => setConfirmDelete(false)}
                          className="rounded-[12px] bg-surface-tile px-3 py-1.5 text-xs font-medium text-ink-secondary"
                        >
                          Cancel
                        </button>
                      </div>
                    )}
                    <button
                      type="submit"
                      disabled={savingSettings}
                      className="inline-flex items-center gap-1.5 rounded-[12px] bg-dark-base px-4 py-1.5 text-xs font-semibold text-white disabled:opacity-50"
                    >
                      <Save className="h-3.5 w-3.5" />
                      {savingSettings ? 'Saving...' : 'Save Settings'}
                    </button>
                  </div>
                </div>

                {settingsMsg && (
                  <div className="mt-3 rounded-[12px] bg-emerald/15 px-3 py-2 text-xs font-medium text-[#1b7a46]">
                    {settingsMsg}
                  </div>
                )}

                <div className="mt-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                  <div>
                    <label className="block text-xs font-medium text-ink-secondary">Project Type</label>
                    <select
                      value={editProjectType}
                      onChange={(e) => setEditProjectType(e.target.value === 'static' ? 'static' : 'vps')}
                      className="mt-1 w-full rounded-[12px] bg-surface-tile px-3 py-2 text-xs text-ink-primary"
                    >
                      <option value="vps">VPS / Full-Stack (Docker + DB)</option>
                      <option value="static">Static / Cloudflare / Edge</option>
                    </select>
                  </div>
                  <div>
                    <label className="block text-xs font-medium text-ink-secondary">Live App URL</label>
                    <input
                      value={editAppURL}
                      onChange={(e) => setEditAppURL(e.target.value)}
                      placeholder="https://app.reynaldirafi.my.id"
                      className="mt-1 w-full rounded-[12px] bg-surface-tile px-3 py-2 font-mono text-xs text-ink-primary"
                    />
                  </div>
                  <div>
                    <label className="block text-xs font-medium text-ink-secondary">Git Repository</label>
                    <input
                      value={editRepoURL}
                      onChange={(e) => setEditRepoURL(e.target.value)}
                      placeholder="https://github.com/user/repo"
                      className="mt-1 w-full rounded-[12px] bg-surface-tile px-3 py-2 font-mono text-xs text-ink-primary"
                    />
                  </div>
                  {editProjectType === 'vps' && (
                    <>
                      <div>
                        <label className="block text-xs font-medium text-ink-secondary">Target VPS Node</label>
                        <select
                          value={editNodeId}
                          onChange={(e) => setEditNodeId(e.target.value)}
                          className="mt-1 w-full rounded-[12px] bg-surface-tile px-3 py-2 text-xs text-ink-primary"
                        >
                          <option value="">Unassigned</option>
                          {nodes.map((n) => (
                            <option key={n.id} value={n.id}>
                              {n.name} ({n.hostname})
                            </option>
                          ))}
                        </select>
                      </div>
                      <div>
                        <label className="block text-xs font-medium text-ink-secondary">Container Names (comma-separated)</label>
                        <input
                          value={editContainers}
                          onChange={(e) => setEditContainers(e.target.value)}
                          placeholder="web-app, api-server"
                          className="mt-1 w-full rounded-[12px] bg-surface-tile px-3 py-2 font-mono text-xs text-ink-primary"
                        />
                      </div>
                      <div>
                        <label className="block text-xs font-medium text-ink-secondary">Docker Compose Path on VPS</label>
                        <input
                          value={editComposePath}
                          onChange={(e) => setEditComposePath(e.target.value)}
                          placeholder="/opt/my-app/docker-compose.yml"
                          className="mt-1 w-full rounded-[12px] bg-surface-tile px-3 py-2 font-mono text-xs text-ink-primary"
                        />
                      </div>
                    </>
                  )}
                </div>
              </form>
            </div>
          )}

          {tab === 'topology' && (
            <div className="mt-6 grid gap-5 lg:grid-cols-2">
              <div className="rounded-[24px] border border-hairline bg-graph-paper p-5">
                <h3 className="text-sm font-semibold">Linked Infrastructure Map</h3>
                <div className="mt-4 space-y-3 text-xs">
                  <div className="rounded-[16px] border border-hairline bg-canvas p-3.5">
                    <div className="text-ink-micro">Source & Commit</div>
                    <div className="mt-1 font-mono font-semibold">
                      {detail.project.branch} @ {detail.project.active_commit}
                    </div>
                  </div>
                  <div className="rounded-[16px] border border-hairline bg-canvas p-3.5">
                    <div className="text-ink-micro">Target VPS Nodes</div>
                    <div className="mt-1 font-mono">
                      {detail.project.node_ids?.length
                        ? detail.project.node_ids.join(', ')
                        : 'None linked'}
                    </div>
                  </div>
                  <div className="rounded-[16px] border border-hairline bg-canvas p-3.5">
                    <div className="text-ink-micro">Mapped Containers</div>
                    <div className="mt-1 font-mono">
                      {detail.project.containers?.length
                        ? detail.project.containers.join(', ')
                        : 'None mapped'}
                    </div>
                  </div>
                </div>
              </div>

              <div className="overflow-x-auto rounded-[24px] bg-canvas p-4 sm:p-5">
                <div className="flex items-center justify-between">
                  <h3 className="text-sm font-semibold">nodos.json Manifest</h3>
                  <button
                    onClick={handleSyncManifest}
                    className="rounded-[12px] bg-vermilion px-3.5 py-1.5 text-xs font-semibold text-white transition hover:brightness-110"
                  >
                    Validate & Sync
                  </button>
                </div>
                <textarea
                  value={manifestText}
                  onChange={(e) => setManifestText(e.target.value)}
                  rows={12}
                  className="mt-3 w-full rounded-[16px] border border-hairline bg-surface-outer p-4 font-mono text-xs text-ink-primary focus:outline-2 focus:outline-vermilion"
                />
                {syncMsg && <p className="mt-2 text-xs font-medium text-emerald">{syncMsg}</p>}
              </div>
            </div>
          )}

          {tab === 'deploy' && (
            <div className="mt-6 space-y-5">
              <div className="flex flex-wrap items-center gap-3 rounded-[24px] bg-canvas p-5">
                <input
                  value={commitInput}
                  onChange={(e) => setCommitInput(e.target.value)}
                  placeholder="Optional commit SHA or tag (leave empty for HEAD)"
                  className="flex-1 rounded-[14px] bg-surface-tile px-4 py-2.5 font-mono text-xs focus:outline-2 focus:outline-vermilion"
                />
                <button
                  onClick={() => handleDeploy()}
                  className="inline-flex items-center gap-1.5 rounded-[14px] bg-vermilion px-5 py-2.5 text-xs font-semibold text-white"
                >
                  <Rocket className="h-3.5 w-3.5" /> Trigger Deploy
                </button>
              </div>

              {deployLog && <TerminalPanel title="Latest Deploy Output" output={deployLog} />}

              <div className="overflow-x-auto rounded-[24px] bg-canvas p-4 sm:p-5">
                <h3 className="text-sm font-semibold">Deployment History</h3>
                <div className="mt-3 space-y-2">
                  {detail.deployments.length === 0 ? (
                    <p className="text-xs text-ink-secondary">No deployments recorded yet.</p>
                  ) : (
                    detail.deployments.map((d) => (
                      <div
                        key={d.id}
                        className="flex flex-wrap items-center justify-between gap-2 rounded-[14px] bg-surface-outer px-4 py-3 text-xs"
                      >
                        <div className="flex items-center gap-3">
                          <StatusBadge status={d.status} />
                          <span className="font-mono font-semibold">{d.commit_sha}</span>
                          <span className="text-ink-micro">
                            by {d.triggered_by} · {timeAgo(d.created_at)}
                          </span>
                        </div>
                        <button
                          onClick={() => handleDeploy(d.commit_sha)}
                          className="inline-flex items-center gap-1 rounded-[10px] border border-hairline bg-canvas px-3 py-1 font-medium text-ink-primary hover:bg-surface-tile"
                        >
                          <RotateCcw className="h-3 w-3" /> Rollback to this
                        </button>
                      </div>
                    ))
                  )}
                </div>
              </div>
            </div>
          )}

          {tab === 'secrets' && (
            <div className="mt-6 space-y-5">
              <form
                onSubmit={handleSaveSecret}
                className="flex flex-wrap items-center gap-3 rounded-[24px] bg-canvas p-5"
              >
                <KeyRound className="h-4 w-4 text-vermilion" />
                <input
                  value={secKey}
                  onChange={(e) => setSecKey(e.target.value)}
                  placeholder="KEY_NAME (e.g. DATABASE_URL)"
                  className="w-56 rounded-[14px] bg-surface-tile px-3.5 py-2 font-mono text-xs"
                />
                <input
                  value={secVal}
                  onChange={(e) => setSecVal(e.target.value)}
                  placeholder="Secret value (encrypted with AES-256-GCM)"
                  className="flex-1 rounded-[14px] bg-surface-tile px-3.5 py-2 font-mono text-xs"
                />
                <button
                  type="submit"
                  className="rounded-[14px] bg-vermilion px-4 py-2 text-xs font-semibold text-white transition hover:brightness-110"
                >
                  Save Secret
                </button>
                <button
                  type="button"
                  onClick={() => setRevealSecrets(!revealSecrets)}
                  className="inline-flex items-center gap-1 rounded-[14px] bg-surface-tile px-3.5 py-2 text-xs font-medium"
                >
                  {revealSecrets ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                  {revealSecrets ? 'Mask' : 'Reveal'}
                </button>
              </form>

              <div className="overflow-x-auto rounded-[24px] bg-canvas p-4 sm:p-5">
                <table className="w-full text-left text-xs">
                  <thead className="border-b border-hairline text-ink-micro">
                    <tr>
                      <th className="py-2">Key</th>
                      <th className="py-2">Value</th>
                      <th className="py-2">Ver</th>
                      <th className="py-2">Updated</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-hairline font-mono">
                    {secrets.map((s) => (
                      <tr key={s.id}>
                        <td className="py-2.5 font-semibold">{s.key_name}</td>
                        <td className="py-2.5 text-ink-secondary">
                          {revealSecrets ? s.plain_value : s.masked_value}
                        </td>
                        <td className="py-2.5">v{s.version}</td>
                        <td className="py-2.5 text-ink-micro">{timeAgo(s.updated_at)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          )}

          {tab === 'sdk' && (
            <div className="mt-6 grid gap-5 lg:grid-cols-2">
              <TerminalPanel
                title="Go SDK Integration (net/http)"
                subtitle="github.com/reynboo/nodos/sdk/go"
                output={`client := nodos.New(nodos.Config{
  Endpoint:  windowOrEnv("${sdkOrigin}"),
  IngestKey: "<YOUR_NODOS_INGEST_KEY>",
  ProjectID: "${detail.project.id}",
})
http.ListenAndServe(":8080", client.Middleware(router))`}
              />
              <TerminalPanel
                title="TypeScript / Express Middleware"
                subtitle="@nodos/sdk"
                output={`import { createNodosMiddleware } from './sdk/js'

app.use(createNodosMiddleware({
  endpoint: process.env.NODOS_ENDPOINT || "${sdkOrigin}",
  ingestKey: process.env.NODOS_INGEST_KEY!,
  projectId: "${detail.project.id}",
}))`}
              />
            </div>
          )}
        </div>
      )}

      {/* Create Project Modal */}
      {showCreate && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/20 p-4 backdrop-blur-xs">
          <div className="w-full max-w-lg rounded-[28px] border border-hairline bg-canvas p-7 shadow-card-float">
            <div className="flex items-center justify-between">
              <h3 className="text-xl font-semibold">Register Mandatory Project</h3>
              <button
                onClick={() => setShowCreate(false)}
                className="rounded-[10px] bg-surface-tile px-3 py-1 text-xs font-semibold text-ink-primary hover:bg-hairline"
              >
                Close
              </button>
            </div>

            {createdKey ? (
              <div className="mt-5 space-y-4">
                <div className="rounded-[16px] bg-emerald/15 p-4 text-xs text-[#1b7a46]">
                  Project registered! Copy this one-time SDK Ingest Key now:
                </div>
                <pre className="overflow-auto rounded-[16px] border border-hairline bg-surface-outer p-4 font-mono text-xs text-ink-primary">
                  NODOS_INGEST_KEY={createdKey}
                </pre>
              </div>
            ) : (
              <form onSubmit={handleCreate} className="mt-5 space-y-3.5">
                <input
                  required
                  value={newName}
                  onChange={(e) => setNewName(e.target.value)}
                  placeholder="Project Name (e.g. Caldera Oven)"
                  className="w-full rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm"
                />
                <select
                  value={newProjectType}
                  onChange={(e) => setNewProjectType(e.target.value === 'static' ? 'static' : 'vps')}
                  className="w-full rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm"
                >
                  <option value="vps">VPS / Full-Stack (Docker + DB)</option>
                  <option value="static">Static / Cloudflare / Edge</option>
                </select>
                <input
                  value={newAppURL}
                  onChange={(e) => setNewAppURL(e.target.value)}
                  placeholder="Live App URL (e.g. https://www.calderaoven.web.id)"
                  className="w-full rounded-[14px] bg-surface-tile px-4 py-2.5 font-mono text-xs"
                />
                <input
                  value={newRepo}
                  onChange={(e) => setNewRepo(e.target.value)}
                  placeholder="Git Repository (e.g. https://github.com/user/repo)"
                  className="w-full rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm"
                />
                {newProjectType === 'vps' && (
                  <>
                    <select
                      value={newNode}
                      onChange={(e) => setNewNode(e.target.value)}
                      className="w-full rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm"
                    >
                      <option value="">Select Target VPS Node (optional)</option>
                      {nodes.map((n) => (
                        <option key={n.id} value={n.id}>
                          {n.name} ({n.hostname})
                        </option>
                      ))}
                    </select>
                    <input
                      value={newComposePath}
                      onChange={(e) => setNewComposePath(e.target.value)}
                      placeholder="Compose Path on VPS (optional, e.g. /opt/app/docker-compose.yml)"
                      className="w-full rounded-[14px] bg-surface-tile px-4 py-2.5 font-mono text-xs"
                    />
                    <input
                      value={newContainers}
                      onChange={(e) => setNewContainers(e.target.value)}
                      placeholder="Container names comma-separated (e.g. billing-api, worker)"
                      className="w-full rounded-[14px] bg-surface-tile px-4 py-2.5 text-sm"
                    />
                  </>
                )}
                {actionErr && (
                  <div className="rounded-[12px] border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700">
                    {actionErr}
                  </div>
                )}
                <button
                  type="submit"
                  className="w-full rounded-[14px] bg-vermilion py-3 text-sm font-semibold text-white"
                >
                  Create & Issue SDK Key
                </button>
              </form>
            )}
          </div>
        </div>
      )}

      <ConfirmModal
        open={!!restoreTarget}
        title="Rollback Database Snapshot"
        description={`This restores database "${restoreTarget?.db.db_name}" on ${restoreTarget?.db.name} using snapshot ${restoreTarget?.backup.file_path}.`}
        confirmWord={restoreTarget?.db.db_name}
        confirmLabel="Confirm Rollback"
        onCancel={() => setRestoreTarget(null)}
        onConfirm={handleRestoreDB}
      />
    </div>
  )
}
