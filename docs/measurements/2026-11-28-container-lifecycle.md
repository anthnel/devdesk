# Docker et Podman : start, stop, restart, pause, unpause selon l'état du conteneur (OC-29, DEVDESK-827)

Note de mesure du 2026-11-28. Aucun code produit n'a été touché. Elle répond aux risques R1 (`stop` d'un conteneur en pause sous Podman) et R2 (états de Podman) du plan DEVDESK-827. Les textes sont reproduits tels quels ; les conclusions sont dans la dernière section.

Convention : **Fait mesuré** = observé. **Non mesuré** = dit comme tel.

## Machine et versions

| | |
|---|---|
| Machine | VM Incus de test (une par moteur), Ubuntu 24.04, noyau 6.8, cgroup v2, restaurées depuis le snapshot `clean` par `reset.sh <moteur> <n\|n1>` avant et après chaque série |
| Docker | N = 29.10.1, N-1 = 28.5.2, rootful (root) |
| Podman | N = 6.2.1, N-1 = 5.8.11, **rootless** (compte `fixture-user`, uid 2000) et **rootful** (root) pour comparer |
| Image | `docker.io/library/alpine@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf`, tirée une fois par série (comme `contract.sh`), jamais d'autre pull ; conteneurs créés avec `create --pull=never` |
| Conteneurs | `create --label devdesk.test=<run> --name ddc-<run>-<role> <image> sleep 600` ; `sleep` en PID 1 ignore SIGTERM, donc tout arrêt d'un conteneur en marche attend la grâce de 10 s |
| Méthode | un script shell par série (non versionné), sur un seul conteneur qui traverse les états dans l'ordre du tableau, puis deux conteneurs `created` frais ; pour chaque commande : argv, code, durée, stdout et stderr à l'octet près (`cat -A`) ; après chacune, l'état lu par `ps -a --filter name=... --format '{{.State}}'` et par `inspect --format '{{.State.Status}}'` ; tout conteneur du run supprimé à la fin (aucun reste) |
| Limite | les ID passés aux verbes sont les **64 hex** complets, pas les 12 hex que `ps` donne à DevDesk (OC-22, DEVDESK-949) ; non mesuré avec l'ID court |

Expurgation : `<ID>` = ID de conteneur, `<name>` = nom `ddc-<run>`, `<time>` = horodatage `time="..."` de Podman ; le compte non privilégié est `fixture-user`. Aucun hôte, aucune adresse. Les durées sont indicatives (un échantillon par case).

Les quatre configurations obligatoires (Docker 29, Docker 28, Podman 6 rootless, Podman 5 rootless) et les deux rootful de Podman donnent **les mêmes codes, états et textes** (seuls l'horodatage et les durées varient), sauf mention contraire : une colonne par moteur suffit.

## Résultats

Colonnes : **Docker** = 29.10.1 et 28.5.2 identiques sauf mention ; **Podman** = 6.2.1 et 5.8.11, rootless et rootful identiques. « Après » : état lu par `ps` puis `inspect` (toujours égaux).

| Cas (état avant → verbe) | Docker : code, après | Podman : code, après |
|---|---|---|
| `created` → `start` | 0, `running` | 0, `running` |
| `running` → `start` | 0, `running` (sans effet, silencieux) | 0, `running` (sans effet, silencieux) |
| `running` → `stop` (~10,5 à 11,3 s) | 0, `exited` | 0, `exited` ; stderr : `time="<time>" level=warning msg="StopSignal SIGTERM failed to stop container <name>-c1 in 10 seconds, resorting to SIGKILL"` |
| `exited` → `stop` | 0, `exited` (sans effet) | 0, `exited` (sans effet) |
| `created` → `stop` | 0, `created` (sans effet) | 0, `created` (sans effet) |
| `exited` → `start` (après `stop`) | 0, `running` | 0, `running` |
| `exited` → `restart` | 0, `running` | 0, `running` |
| `created` → `restart` | 0, `running` | 0, `running` |
| `running` → `restart` (~11 à 12,7 s) | 0, `running` | 0, `running` ; même avertissement SIGKILL que `stop` |
| `running` → `pause` | 0, `paused` | 0, `paused` |
| `created` → `pause` | 0, `paused` (!) | 0, `paused` (!) |
| `paused` → `unpause` | 0, `running` | 0, `running` |
| **`paused` → `stop`** | **0, `exited`** (~10,5 s) | **125, reste `paused`** (voir ci-dessous) |
| `paused` → `restart` | 0, `running` (~11 s) | 125, reste `paused` |
| `paused` → `start` (état non atteint, voir plus bas) | non sondé | 125, reste `paused` |
| `paused` → `pause` | 1, reste `paused` | 125, reste `paused` |
| `running` → `unpause` | 1, reste `running` | 125, reste `running` |
| `exited` → `unpause` | 1, reste `exited` | 125, reste `exited` |
| `created` → `unpause` | 1, reste `created` | 125, reste `created` |
| `exited` → `pause` | 1, reste `exited` | 125, reste `exited` |

Sur chaque réussite, stdout est `<ID>` suivi d'un retour à la ligne (l'ID reçu en argument, les deux moteurs) ; sur chaque refus stdout est vide.

### Textes de refus (stderr verbatim, retour à la ligne final inclus)

**Docker** (code 1, identique en 29 et 28, à la casse près d'un « Container » / « container » indiqué) :

| Cas | stderr |
|---|---|
| `unpause`, non en pause (`running`, `exited`, `created`) | `Error response from daemon: Container <ID> is not paused` |
| `pause`, arrêté (`exited`) | `Error response from daemon: container <ID> is not running` |
| `pause`, déjà en pause | 29.10.1 : `Error response from daemon: container <ID> is already paused` ; 28.5.2 : `Error response from daemon: Container <ID> is already paused` |

**Podman** (code 125, 6.2.1 et 5.8.11, les deux modes) :

| Cas | stderr |
|---|---|
| `unpause`, non en pause | `Error: "<ID>" is not paused, can't unpause: container state improper` |
| `pause`, arrêté (`exited`) | `Error: "exited" is not running, can't pause: container state improper` (le texte cite l'état, pas l'ID) |
| `pause`, déjà en pause | `Error: "<ID>" is already paused: container state improper` |
| `restart`, en pause | `Error: unable to restart a container in a paused or unknown state: container state improper` |
| **`stop`, en pause** | `Error: container <ID> is running or paused, refusing to clean up: container state improper` (code 125, 90 à 560 ms, état inchangé `paused`) |
| `start`, en pause | `Error: unable to start container "<ID>": container <ID> must be in Created or Stopped state to be started: container state improper` |

Sur les trois versions de ces refus propres à Podman, tous les textes finissent par `container state improper`.

## États lus

Tous lus à l'identique par `ps -a --format '{{.State}}'` et `inspect --format '{{.State.Status}}'` sur les six configurations :

| État | Atteint par | Docker | Podman |
|---|---|---|---|
| `created` | `create`, ou `stop` sur un `created` | `created` | `created` |
| `running` | `start`, `restart`, `unpause` | `running` | `running` |
| `exited` | `stop` d'un conteneur en marche | `exited` | `exited` (jamais `stopped`) |
| `paused` | `pause` | `paused` | `paused` |

**Non atteints dans ce relevé** : `restarting`, `dead`, `removing` (Docker), `stopped`, `initialized`, `configured`, `unknown` (Podman). **Non mesuré.** En particulier `stopped` n'est apparu à aucun moment, ni après `stop` ni après `restart` ; le plan l'avait vu dans la mesure `2026-11-28-container-usage-shapes.md` §C, pas ici.

Un seul point de forme : après `pause` d'un conteneur `created` (case ci-dessus), les deux moteurs rendent `paused` alors que le conteneur n'a jamais tourné ; ce n'est pas un refus. Ce cas n'est pas offert par la matrice.

## Ce que cela dit pour K

1. **Matrice état → actions** du plan §4.1 : confirmée sur les six configurations, pour les états atteints (`created`, `running`, `exited`, `paused`). Chaque action offerte réussit (code 0, état attendu après) : `created` : `start` ; `exited` : `start`, `restart` ; `running` : `stop`, `restart`, `pause` ; `paused` : `unpause`. **Exception : `paused` → `Stop` sur Podman.**
2. **`stop` d'un conteneur en pause sous Podman : échec.** Podman 6.2.1 et 5.8.11, rootless et rootful, code 125, stderr `Error: container <ID> is running or paused, refusing to clean up: container state improper`, conteneur toujours `paused`. Docker 29 et 28 : réussit (0, `exited`, ~10,5 s). Le critère 3 (`Stop` offert sur un conteneur en pause) est donc **faux sur Podman** en l'état : l'action offerte échouerait à chaque fois, et DevDesk dirait `Action failed — check logs`. Le plan §6 (R1) prévoyait ce cas : figer la mesure et poser la question. Options pour la décision, non tranchées ici : retirer `Stop` de `paused` pour Podman seulement ; ou le retirer partout et ne laisser que `Resume` (puis `Stop`) ; ou enchaîner `unpause` puis `stop` (nouvelle décision, deux verbes). `unpause` puis `stop` n'est pas mesuré en séquence ici, mais chacun est mesuré seul (`unpause` d'un conteneur en pause réussit sur Podman, `stop` d'un conteneur en marche aussi).
3. **`restart` d'un conteneur en pause** : réussit sur Docker, échoue sur Podman (125, `unable to restart a container in a paused or unknown state`). La matrice ne l'offre pas ; à ne pas ajouter.
4. **Verbes sans effet silencieux** : `start` d'un `running`, `stop` d'un `exited` ou d'un `created` rendent 0 sans rien changer, sur les deux moteurs. Le critère 5 (aucune variante sans effet) ne peut donc pas s'en remettre au moteur : la revérification de l'état au choix (plan §3.2 option A) est nécessaire, l'option B laisserait ces cas passer en silence.
5. **Refus d'un verbe dans un état inattendu** : seuls `pause` et `unpause` refusent côté Docker (code 1, texte ci-dessus) ; côté Podman tous les refus sortent en 125 avec le suffixe `container state improper`. Ces textes ne sont **pas** des classes à lire par DevDesk (le pied de page garde `Action failed — check logs`, OC-24 critère 6) ; ils servent à reconnaître, dans le journal, une course d'état.
6. **États exacts** : `ps` et `inspect` concordent (`created`, `running`, `exited`, `paused`) sur Docker et Podman ; `stopped` de Podman n'a pas été observé ici (question Q1 du plan : la sonde S7 reste ouverte, pas de relevé de `start` ni `restart` sur `stopped`).
7. **Durées** : un `stop` ou `restart` d'un conteneur en marche dont le PID 1 ignore SIGTERM dure 10,5 à 12,7 s sur les deux moteurs ; `start`, `pause`, `unpause` et les refus répondent en moins de 3 s (la plupart en moins de 0,6 s). Podman ajoute l'avertissement SIGKILL sur stderr d'un `stop` ou `restart` qui réussit (code 0) : il ne faut pas lire stderr comme un échec.
8. **Aucune sortie d'erreur ne parle d'un état `Paused` sous Podman** pour `Running` : non sondé ici (déjà établi dans la mesure `container-usage-shapes` §C).

## Limites

Un échantillon par case et par configuration ; les ID sont longs (64 hex) ; l'ordre des verbes sur un même conteneur compte (deux cases `pause running (again)` ont été sondées sur un conteneur resté en pause après un `restart` refusé sous Podman : elles montrent `already paused` et non un `pause` réussi, ce que le tableau note à la ligne `paused → pause`) ; aucune sonde de `restarting`, `dead`, `removing`, `stopped`, `initialized`. État final des VM : restaurées au snapshot `clean`, ligne du dernier passage (Docker n1, Podman n1), aucun conteneur du run restant.
