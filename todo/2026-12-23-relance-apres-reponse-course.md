# Une relance peut partir dans les minutes qui suivent une réponse (course relève / envoi)

Relevé du 23/12/2026, en lecture seule, depuis le 09/12 : une relance automatique est partie chez un prospect
entre l'arrivée de sa réponse et sa détection par la relève IMAP.
- nkierikillian : 1 relance chez 1 prospect, sur 31 réponses détectées en 12 min au plus.
- animalsd : 2 relances chez 2 prospects, sur 74 réponses détectées en 18 min au plus.
- sirpe : 0, malgré une réponse détectée 43,5 h en retard (aucun envoi après le 09/12).

Méthode : `veridian_contact_reply.replied_at` est la date du message et `created_at` celle de sa détection.
Une ligne de `message_history` (automation ou diffusion, non échouée) envoyée au même contact entre les deux
est une relance partie à tort.

## Correctif à faire
Juste avant d'envoyer une relance (étape J+n d'une séquence), relire la boîte de l'expéditeur pour ce seul contact :
une recherche IMAP `FROM <contact> SINCE <date du J0>` sur la boîte liée au profil, bornée à quelques secondes.
Une réponse trouvée : la relance ne part pas, et la sortie sur réponse s'applique comme si la relève l'avait vue.
Si la recherche échoue ou dépasse le délai, la relance part comme aujourd'hui. Le contrôle ne doit jamais bloquer
l'envoi.

Points à trancher :
- Coût : une connexion IMAP par relance, à mutualiser par boîte et par cycle du worker.
- Place dans la cascade de portes du worker (règle 4 du CLAUDE.md) : à relire en entier avant d'insérer la porte.
- Ne s'applique qu'aux relances d'une séquence, jamais au J0 ni au transactionnel.
- Preuve : un test qui fait partir une relance alors qu'une réponse attend dans la boîte (rouge), puis vert.
