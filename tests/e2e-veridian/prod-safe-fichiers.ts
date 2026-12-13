import { readdirSync, readFileSync } from 'node:fs'
import { join, relative } from 'node:path'

// Fichiers chargés par l'e2e prod (E2E_PROD_MODE=1), 13/12/2026.
//
// Playwright CHARGE toutes les specs avant de filtrer par --grep. Or la plupart lèvent une exception au chargement sans
// HUB_API_SECRET, et la prod n'a plus ce secret (jeton du compte de service, hub-signature.ts). En prod on ne charge donc
// que les fichiers qui portent un test @prod-safe. La liste se lit dans les fichiers eux-mêmes, jamais à la main : un
// nouveau test @prod-safe est chargé sans qu'on y pense. Une mention en commentaire (« PAS de @prod-safe ») ne compte pas.

function estCommentaire(ligne: string): boolean {
  const t = ligne.trimStart()
  return t.startsWith('//') || t.startsWith('*') || t.startsWith('/*')
}

/** Chemins relatifs à `specsDir` des specs qui portent @prod-safe hors commentaire, triés. */
export function fichiersProdSafe(specsDir: string): string[] {
  const trouves: string[] = []
  const parcourir = (dir: string) => {
    for (const e of readdirSync(dir, { withFileTypes: true })) {
      const p = join(dir, e.name)
      if (e.isDirectory()) parcourir(p)
      else if (e.name.endsWith('.spec.ts')) {
        const marque = readFileSync(p, 'utf8')
          .split('\n')
          .some((l) => l.includes('@prod-safe') && !estCommentaire(l))
        if (marque) trouves.push(relative(specsDir, p))
      }
    }
  }
  parcourir(specsDir)
  return trouves.sort()
}
