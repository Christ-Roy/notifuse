// Veridian fork — bouton « Connecter Gmail » (19/12/2026, VER-289, fiche 112).
//
// Le consentement Google se fait AU HUB (scope gmail.send seul), dans une fenêtre surgissante : Google refuse
// d'être affiché dans un cadre. Le Hub revient sur cette page avec ?mail_status=… ; la fenêtre prévient la page
// mère et se ferme, et la page mère crée le profil « Gmail (Hub) » (emailProfiles.create, type gmail_hub). Le
// serveur lit lui-même au Hub le Gmail relié de la personne : aucune adresse, aucun mot de passe ne transite ici.
// Fenêtre surgissante bloquée : la page part au Hub et revient, le profil est créé au retour, de même.
import { useCallback, useEffect, useRef, useState } from 'react'
import { App, Button, Space, Typography } from 'antd'
import { GoogleOutlined } from '@ant-design/icons'
import { useLingui } from '@lingui/react/macro'
import { emailProfilesCreateService, type GmailAccounts } from '../../services/api/veridian_email_profiles'
import { veridianApi } from '../../services/api/veridian'

export const VERIDIAN_HUB_DEFAUT = 'https://app.veridian.site'
export const MESSAGE_GMAIL = 'veridian-gmail-relie'
export type MailStatus = 'connected' | 'denied' | 'limit_reached' | 'deja_relie' | 'expired' | 'invalid_state' | 'oauth_failed'
const STATUTS: MailStatus[] = ['connected', 'denied', 'limit_reached', 'deja_relie', 'expired', 'invalid_state', 'oauth_failed']

/** L'adresse du consentement au Hub, qui revient sur `retour` (https, hôte autorisé par le Hub). */
export function urlConnexionGmail(hubUrl: string | undefined, retour: string): string {
  const base = (hubUrl || VERIDIAN_HUB_DEFAUT).replace(/\/+$/, '')
  return `${base}/api/gmail/connect?return=${encodeURIComponent(retour)}`
}

/** « 2 / 5 Gmail connected » (limite du plan au Hub), « 2 Gmail connected » sans limite, rien sans boîte. */
/** Réponse du serveur ramenée à une forme sûre : une réponse incomplète (serveur ancien, proxy) ne casse jamais la page. */
export function comptesSurs(r: unknown): GmailAccounts | null {
  if (!r || typeof r !== 'object' || !Array.isArray((r as GmailAccounts).comptes)) return null
  const a = r as GmailAccounts
  return { comptes: a.comptes, limite: typeof a.limite === 'number' ? a.limite : null }
}

/** La page de retour : cette page, sans ses paramètres (le Hub y ajoute ?mail_status=…). */
export function urlRetour(location: Pick<Location, 'origin' | 'pathname'>): string {
  return `${location.origin}${location.pathname}`
}

/** Le statut rendu par le Hub, ou null s'il n'y en a pas (ou s'il est inconnu). */
export function statutRetour(search: string): MailStatus | null {
  const s = new URLSearchParams(search).get('mail_status')
  return s && (STATUTS as string[]).includes(s) ? (s as MailStatus) : null
}

interface Props {
  workspaceId: string
  onConnected: () => void
}

export function VeridianConnectGmailButton({ workspaceId, onConnected }: Props) {
  const { message } = App.useApp()
  const { t } = useLingui()

  const messageStatut = (s: MailStatus): string => {
    switch (s) {
      case 'denied':
        return t`Google access was not granted: nothing was connected.`
      case 'limit_reached':
        return t`Your plan's limit of connected Gmail accounts is reached.`
      case 'deja_relie':
        return t`This Gmail account is already connected by someone else.`
      case 'expired':
        return t`The request expired before your approval at Google. Click « Connect Gmail » again.`
      case 'invalid_state':
        return t`The connection took too long or was opened twice: try again.`
      default:
        return t`Google refused the connection: try again in a moment.`
    }
  }
  const [busy, setBusy] = useState(false)
  const [comptes, setComptes] = useState<GmailAccounts | null>(null)
  const traite = useRef(false)

  const relire = useCallback(async () => {
    try {
      setComptes(comptesSurs(await emailProfilesCreateService.gmailAccounts(workspaceId)))
    } catch {
      setComptes(null) // serveur sans le Hub, ou personne non reliée : le bouton reste, sans compteur
    }
  }, [workspaceId])

  useEffect(() => {
    void relire()
  }, [relire])

  const creer = useCallback(async () => {
    setBusy(true)
    try {
      await emailProfilesCreateService.create({ workspace_id: workspaceId, type: 'gmail_hub' })
      message.success(t`Gmail connected. No campaign uses it until you add it to the rotation.`)
      onConnected()
      void relire()
    } catch (err) {
      message.error(err instanceof Error ? err.message : t`The Gmail profile could not be created`)
    } finally {
      setBusy(false)
    }
  }, [workspaceId, onConnected, message, relire, t])

  const conclure = useCallback(
    (s: MailStatus) => {
      if (s === 'connected') void creer()
      else message.warning(messageStatut(s))
    },
    [creer, message, t]
  )

  // Retour du Hub sur cette page : dans la fenêtre surgissante, on prévient la page mère et on ferme ;
  // sans fenêtre surgissante (bloquée), on conclut ici et on retire le paramètre de l'adresse.
  useEffect(() => {
    if (traite.current) return
    const s = statutRetour(window.location.search)
    if (!s) return
    traite.current = true
    if (window.opener && window.opener !== window) {
      window.opener.postMessage({ type: MESSAGE_GMAIL, status: s }, window.location.origin)
      window.close()
      return
    }
    window.history.replaceState(null, '', urlRetour(window.location))
    conclure(s)
  }, [conclure])

  useEffect(() => {
    const ecoute = (e: MessageEvent) => {
      if (e.origin !== window.location.origin || e.data?.type !== MESSAGE_GMAIL) return
      const s = statutRetour(`?mail_status=${e.data.status}`)
      if (s) conclure(s)
    }
    window.addEventListener('message', ecoute)
    return () => window.removeEventListener('message', ecoute)
  }, [conclure])

  const ouvrir = async () => {
    let hubUrl: string | undefined
    try {
      hubUrl = (await veridianApi.getMode()).hub_url
    } catch {
      hubUrl = undefined
    }
    const url = urlConnexionGmail(hubUrl, urlRetour(window.location))
    const fenetre = window.open(url, 'veridian-gmail', 'width=520,height=680')
    if (!fenetre) window.location.assign(url) // fenêtre surgissante bloquée : on y va, le retour conclut
  }

  const n = comptes?.comptes.length ?? 0
  const limite = comptes?.limite ?? null
  const compteur =
    !comptes || (n === 0 && limite === null)
      ? null
      : limite === null
        ? t`${n} Gmail connected`
        : t`${n} / ${limite} Gmail connected`
  const aReconnecter = (comptes?.comptes ?? []).filter((c) => c.needs_reauth).map((c) => c.email)
  const plein = comptes?.limite != null && comptes.comptes.length >= comptes.limite
  return (
    <Space direction="vertical" size={0} align="end">
      <Button icon={<GoogleOutlined />} loading={busy} onClick={ouvrir} data-veridian-connect-gmail>
        {t`Connect Gmail`}
      </Button>
      {compteur && (
        <Typography.Text type={plein ? 'warning' : 'secondary'} style={{ fontSize: 12 }} data-veridian-gmail-count>
          {compteur}
        </Typography.Text>
      )}
      {aReconnecter.length > 0 && (
        <Typography.Text type="danger" style={{ fontSize: 12 }}>
          {t`To reconnect: ${aReconnecter.join(', ')}`}
        </Typography.Text>
      )}
    </Space>
  )
}
