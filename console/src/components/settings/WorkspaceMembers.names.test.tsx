import { describe, expect, it, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { i18n } from '@lingui/core'
import { I18nProvider } from '@lingui/react'
import { App } from 'antd'
import { WorkspaceMembers, type MemberWithHubName } from './WorkspaceMembers'
import type { WorkspaceMember } from '../../services/api/types'

vi.mock('../../services/api/workspace', () => ({
  workspaceService: { removeMember: vi.fn(), deleteInvitation: vi.fn(), inviteMemberViaHub: vi.fn() }
}))
vi.mock('../../services/api/veridian', () => ({
  veridianApi: { getMode: vi.fn().mockResolvedValue({ mode: 'veridian-managed' }) }
}))

i18n.loadAndActivate({ locale: 'en', messages: {} })

const member = (user_id: string, email: string, name?: string): MemberWithHubName => ({
  user_id,
  workspace_id: 'ws1',
  role: 'member',
  email,
  name,
  type: 'user',
  created_at: '2026-11-01T00:00:00Z',
  updated_at: '2026-11-01T00:00:00Z',
  permissions: {} as WorkspaceMember['permissions']
})

function renderMembers(members: MemberWithHubName[]) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <I18nProvider i18n={i18n}>
        <App>
          <WorkspaceMembers workspaceId="ws1" members={members} loading={false} onMembersChange={vi.fn()} isOwner />
        </App>
      </I18nProvider>
    </QueryClientProvider>
  )
}

// Le nom vient du Hub (users.name, CONTRAT-HUB §3.8, 25/12/2026) : le nom d'abord, l'adresse en second ; l'adresse
// seule quand le nom est vide.
describe('WorkspaceMembers : nom du Hub', () => {
  it('montre le nom puis l’adresse, et l’adresse seule sans nom', () => {
    renderMembers([
      member('u-celine', 'celine.gaetan@example.com', 'Céline Gaetan'),
      member('u-sans', 'sans.nom@example.com', '  '),
      member('u-absent', 'absent@example.com')
    ])
    const ident = screen.getByText('Céline Gaetan').closest('[data-testid="member-identity"]') as HTMLElement
    expect(ident).toBeInTheDocument()
    expect(within(ident).getByText('celine.gaetan@example.com')).toBeInTheDocument()
    const rows = screen.getAllByRole('row')
    const sans = rows.find((r) => within(r).queryByText('sans.nom@example.com')) as HTMLElement
    expect(within(sans).queryByTestId('member-identity')).toBeNull()
    expect(screen.getByText('absent@example.com')).toBeInTheDocument()
    expect(screen.getByRole('columnheader', { name: 'Member' })).toBeInTheDocument()
  })
})
