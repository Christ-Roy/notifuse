import { describe, expect, it } from 'vitest'
import { comptesSurs, statutRetour, urlConnexionGmail, urlRetour, VERIDIAN_HUB_DEFAUT } from './veridian_connect_gmail'

describe('Connecter Gmail (fiche 112)', () => {
  it('ouvre le consentement du Hub avec la page de retour encodée', () => {
    const retour = 'https://notifuse.app.veridian.site/console/workspace/ws1/sending-profiles'
    expect(urlConnexionGmail('https://app.veridian.site/', retour)).toBe(
      'https://app.veridian.site/api/gmail/connect?return=' + encodeURIComponent(retour)
    )
  })

  it('prend le Hub de prod quand le serveur ne le donne pas', () => {
    expect(urlConnexionGmail(undefined, 'https://x/y')).toMatch(new RegExp('^' + VERIDIAN_HUB_DEFAUT + '/api/gmail/connect'))
  })

  it('le retour est la page sans ses paramètres', () => {
    expect(urlRetour({ origin: 'https://n.veridian.site', pathname: '/console/workspace/w/sending-profiles' })).toBe(
      'https://n.veridian.site/console/workspace/w/sending-profiles'
    )
  })

  it('ne retient que les statuts du contrat', () => {
    expect(statutRetour('?mail_status=connected')).toBe('connected')
    expect(statutRetour('?mail_status=limit_reached&x=1')).toBe('limit_reached')
    expect(statutRetour('?mail_status=expired')).toBe('expired')
    expect(statutRetour('?mail_status=<script>')).toBeNull()
    expect(statutRetour('')).toBeNull()
  })

  it('une réponse incomplète du serveur ne casse jamais la page (E2E du 19/12 : {} faisait planter le rendu)', () => {
    expect(comptesSurs({})).toBeNull()
    expect(comptesSurs(null)).toBeNull()
    expect(comptesSurs({ comptes: 'x' })).toBeNull()
    expect(comptesSurs({ comptes: [] })).toEqual({ comptes: [], limite: null })
    expect(comptesSurs({ comptes: [], limite: 5 })).toEqual({ comptes: [], limite: 5 })
  })
})
