# Docker et Podman : la taille d'une image (`Size`) face à l'espace que `rmi` libère (OC-27, DEVDESK-825, sonde P1)

Note de mesure du 2026-11-28. Aucun code produit n'a été touché. Le document donne les valeurs observées, puis ce qu'elles
permettent pour le « up to N » du bilan de `P` sur les images ; il ne fixe aucun libellé.

Convention de lecture : **Fait mesuré** = observé sur les six configurations sauf mention contraire. **Non mesuré** = dit comme tel.

## Machine et versions

| | |
|---|---|
| Machine | VM Incus de test (une par moteur), Ubuntu 24.04, 2 vCPU ; `reset.sh <moteur> <n\|n1>` avant et après chaque série (six séries, une par configuration) |
| Docker | **N = 29.10.1**, **N-1 = 28.5.2**, rootful. Magasin **`overlay2`** sur les deux (`info --format '{{.Driver}}'`), pas le snapshotter containerd |
| Podman | **N = 6.2.1**, **N-1 = 5.8.11**, build statique tiers, pilote `overlay`, **rootless** (compte `fixture-user`, magasin du compte) et **rootful** (`/var/lib/containers/storage`) |
| Image de base | l'image alpine des contrats, épinglée par digest (`CONTRACT_IMAGE` de `versions.env`), tirée une fois par moteur : le seul pull. Aucune autre image n'est tirée |
| Ressources | tout conteneur porte le label `devdesk.test=<run>` et chaque image commitée le label `case=<A\|B\|C>` ; `rmi` ne vise que des IDs de la sonde ; supprimé par le reset |
| Aucun secret | aucun identifiant de registre, aucun login |

## Méthode

1. **Images fabriquées par `run` + `commit`**, jamais par `build`. Premier essai (écarté) : `build` sous docker 29.10.1. Les couches
   des images construites restent tenues par le **cache de build** (BuildKit) : `rmi` d'une image dangling n'a libéré que 24 Ko alors que
   `system df` annonçait 21 Mo de moins. Une mesure par répertoire sur des images construites mesure donc le cache et pas l'image. Les
   conteneurs de la sonde sont supprimés avant chaque mesure, et il n'y a ni cache ni conteneur qui tienne une couche.
2. `base` : alpine + une couche de 20 Mio aléatoires (`dd if=/dev/urandom`), tag `ddprobe/base:1`, qui reste.
3. **Cas A, deux dangling qui partagent des couches** : trois commits successifs de `base` + une couche aléatoire de 10 Mio, sous le même
   tag `ddprobe/a:1`. Les deux premiers deviennent dangling (D1, D2) ; le troisième reste étiqueté. D1 et D2 partagent alpine et la
   couche de 20 Mio avec `base`.
4. **Cas B, une seule dangling** : deux commits de alpine + 10 Mio sous `ddprobe/b:1` ; le premier est dangling. Il ne partage qu'alpine.
5. **Cas C, une dangling qui partage toutes ses couches avec une image étiquetée** : un conteneur `base` + 10 Mio commité deux fois (`LABEL v=1`
   puis `v=2`) sous `ddprobe/c:1`. Les deux images ont les mêmes trois couches ; la première est dangling.
6. Pour chaque cas : `image ls --filter dangling=true --filter label=case=<c> --format '{{json .}}'`, `image inspect --format '{{json .}}' <id>`
   pour chaque dangling (somme des `Size`), `system df` et la taille du magasin avant ; `rmi <id>` nu pour chacune ; `sync`, 3 s, puis les mêmes
   lectures après. **Espace libéré** = différence de `du -sB1` sur la racine du magasin (docker : `DockerRootDir` et `/var/lib/containerd` ;
   podman : `Store.GraphRoot`). Le bruit de cette mesure est d'environ ±70 Ko (observé sur le cas C : -70 Ko à +20 Ko, là où la valeur vraie est 0).

## Ce que disent `Size` et `VirtualSize`

| | Docker 29.10.1 | Docker 28.5.2 | Podman 6.2.1 (rootless et rootful) | Podman 5.8.11 (rootless et rootful) |
|---|---|---|---|---|
| `image inspect` champ `Size` | entier, **octets** | entier, octets | entier, octets | entier, octets |
| `image inspect` champ `VirtualSize` | **absent** | **absent** | présent, **égal à `Size`** | présent, égal à `Size` |
| `Size` d'une image alpine + 20 Mio + 10 Mio | 39 888 739 | 39 888 739 | 40 179 744 ou 40 179 745 | 40 179 745 |
| `image ls --format '{{json .}}'` champ `Size` | **chaîne arrondie** `"39.9MB"` (unités décimales, sans espace) | idem ; `VirtualSize` aussi (chaîne `"39.89MB"`) | nombre entier (octets) dans le JSON ; la chaîne `{{.Size}}` vaut `40.2 MB` (avec espace) | idem |
| `image ls` : `UniqueSize`, `SharedSize` | `"N/A"` | `"N/A"` | `SharedSize` vaut `0` (faux dès que des couches sont partagées) | idem |
| `Size` mesure | la somme des couches de l'image, **partagées comprises** (le cas C le montre : 39,9 Mo pour une image dont `rmi` ne libère rien) | idem | idem | idem |

Faits :

- **Même unité** (octets) pour `inspect .Size` sur les six configurations. Chez Podman, `VirtualSize` répète `Size` et ne dit rien de plus.
- Le **`Size` de la liste** (`image ls`) est, sous docker, une **chaîne arrondie à trois chiffres** (`39.9MB`), sous podman un nombre
  dans le JSON mais une chaîne arrondie avec `{{.Size}}`. Il n'est pas exact et son format change d'un moteur à l'autre : **ne pas
  l'utiliser** pour une somme. `inspect .Size` est la seule source exacte.
- Deux images dangling construites de la même façon diffèrent de 1 octet de `Size` chez Podman (la configuration JSON), sans effet.
- **`SharedSize` et `UniqueSize` ne sont jamais lisibles** : `N/A` chez docker, `0` chez podman. Aucun des deux ne dit ce qu'un `rmi` libérera.

## Résultats : somme des `Size` face à l'espace libéré

Tailles en octets. La dernière colonne dit si `somme des Size >= espace libéré` (la borne haute tient).

| Cas | Configuration | Magasin | Somme des `Size` | Espace libéré (`du`) | `system df` Images avant, après | Borne haute |
|---|---|---|---|---|---|---|
| A (2 dangling, couches partagées) | Docker 29.10.1 | overlay2 | 79 777 478 | 21 110 784 | 60,86 Mo, 39,89 Mo | oui (3,8x) |
| A | Docker 28.5.2 | overlay2 | 79 777 478 | 21 110 784 | 60,86 Mo, 39,89 Mo | oui (3,8x) |
| A | Podman 6.2.1 rootless | overlay | 80 359 489 | 21 082 112 | 61,18 Mo, 40,19 Mo | oui (3,8x) |
| A | Podman 6.2.1 rootful | overlay | 80 359 490 | 21 082 112 | 61,18 Mo, 40,19 Mo | oui (3,8x) |
| A | Podman 5.8.11 rootless | overlay | 80 359 490 | 21 073 920 | 61,18 Mo, 40,19 Mo | oui (3,8x) |
| A | Podman 5.8.11 rootful | overlay | 80 359 490 | 21 073 920 | 61,18 Mo, 40,19 Mo | oui (3,8x) |
| B (1 dangling, alpine partagée) | Docker 29.10.1 | overlay2 | 18 917 219 | 10 555 392 | 60,86 Mo, 50,37 Mo | oui (1,8x) |
| B | Docker 28.5.2 | overlay2 | 18 917 219 | 10 555 392 | 60,86 Mo, 50,37 Mo | oui (1,8x) |
| B | Podman 6.2.1 rootless | overlay | 19 206 197 | 10 547 200 | 61,18 Mo, 50,69 Mo | oui (1,8x) |
| B | Podman 6.2.1 rootful | overlay | 19 206 197 | 10 547 200 | 61,18 Mo, 50,69 Mo | oui (1,8x) |
| B | Podman 5.8.11 rootless | overlay | 19 206 197 | 10 543 104 | 61,18 Mo, 50,69 Mo | oui (1,8x) |
| B | Podman 5.8.11 rootful | overlay | 19 206 197 | 10 543 104 | 61,18 Mo, 50,69 Mo | oui (1,8x) |
| C (1 dangling, tout partagé avec une étiquetée) | Docker 29.10.1 | overlay2 | 39 888 739 | 20 480 (bruit) | 60,86 Mo, 60,86 Mo | oui (libéré : 0) |
| C | Docker 28.5.2 | overlay2 | 39 888 739 | 20 480 (bruit) | 60,86 Mo, 60,86 Mo | oui (libéré : 0) |
| C | Podman 6.2.1 rootless | overlay | 40 179 744 | 16 384 (bruit) | 61,18 Mo, 61,18 Mo | oui (libéré : 0) |
| C | Podman 6.2.1 rootful | overlay | 40 179 741 | 16 384 (bruit) | 61,18 Mo, 61,18 Mo | oui (libéré : 0) |
| C | Podman 5.8.11 rootless | overlay | 40 179 744 | 16 384 (bruit) | 61,18 Mo, 61,18 Mo | oui (libéré : 0) |
| C | Podman 5.8.11 rootful | overlay | 40 179 741 | 16 384 (bruit) | 61,18 Mo, 61,18 Mo | oui (libéré : 0) |

Faits :

- **La borne haute tient dans les 18 mesures (3 cas x 6 configurations)** : la somme des `Size` n'est jamais inférieure à l'espace libéré.
- Les valeurs libérées sont celles qu'on attend : cas A, les deux couches de 10 Mio (plus des métadonnées, 21,1 Mo) ; cas B, la couche de 10 Mio
  (10,5 Mo) ; cas C, rien. La somme des `Size` compte les couches partagées plusieurs fois (alpine et les 20 Mio de `base` pour chaque image),
  d'où un excès de 3,8x (A), 1,8x (B) et un excès sans borne (C : 39,9 Mo annoncés, 0 libéré).
- `system df` confirme la mesure par répertoire (A : -20,97 Mo chez docker 29, -20,99 Mo chez podman). Sous **docker 29**, sa colonne
  `RECLAIMABLE` n'est pas celle de docker 28 ni de podman (51 % puis 26 % au lieu de 100 %) : elle est inexploitable pour un bilan. Le `SIZE` de
  `system df` reste correct.
- Cas C : **une image dangling dont toutes les couches sont tenues par une image étiquetée ne libère rien**, et pourtant `Size` dit 39,9 Mo.

## Limites de cette mesure

- **Magasin containerd non mesuré** (sonde P2 du plan) : docker 29.10.1 de la VM tourne sur `overlay2`, pas sur le snapshotter
  `overlayfs`. Sous ce snapshotter, `Size` peut être la taille compressée et la somme pourrait passer **sous** l'espace libéré : la borne
  haute n'est pas établie pour un docker configuré ainsi. Le plan prévoit d'omettre la taille hors `overlay2` et podman.
- Des images fabriquées par `commit` (couches non compressées, sans empreinte de registre) : seule l'alpine épinglée est une image tirée ; la forme de `Size` d'une grande image tirée n'est pas vérifiée.
- Précision de l'espace libéré : ±70 Ko (`du` au bloc). Les cas A et B ont une marge très supérieure à ce bruit ; le cas C se lit « zéro ».
- Podman rootless et rootful donnent les mêmes valeurs au bruit près ; un magasin de podman sur un autre pilote (`vfs`, `btrfs`) n'est pas mesuré.
- Une image dont la lecture d'`inspect` échoue : non mesuré ici (le plan la couvre : taille omise).

## Ce que cela dit pour `up to N`

1. **La somme des `Size` lus par `image inspect` est une borne haute de l'espace libéré sur les 4 configurations demandées**
   (docker 29.10.1 et 28.5.2 rootful, podman 6.2.1 et 5.8.11 rootless), et sur podman rootful : 18 mesures sur 18, magasin `overlay2` ou
   `overlay`. Elle ne peut pas être exacte : elle compte plusieurs fois ce que deux images partagent, et compte pour rien le fait qu'une image
   étiquetée tienne les mêmes couches. Le mot « up to » est donc juste, **« up to » ne veut pas dire « environ »** : l'excès va de 1,8x
   à 3,8x ici, et il est sans borne quand les couches sont tenues par ailleurs.
2. **Une seule source exacte** : `inspect .Size` (entier, octets, même unité sur les six). Pas `image ls` (chaîne arrondie, format qui change
   d'un moteur à l'autre), pas `VirtualSize` (absent chez docker, égal à `Size` chez podman), pas `SharedSize` ni `UniqueSize` (`N/A` ou 0).
3. **Règle à retenir** : n'afficher la taille que si **toutes** les tailles des images **retirées** ont été lues (octets, entiers, > 0) ; une
   somme dont un terme manque n'est plus une borne haute, donc pas de `up to` du tout (aucune valeur approchée, aucun zéro). Cette règle est
   celle du plan (étape 3, `prunedUpTo`) et cette mesure la confirme.
4. **Rien ne dit que la somme est proche de la réalité** : l'afficher à un utilisateur comme un gain (« up to 150.3 MB ») peut promettre bien
   plus que ce que `df` verra. Le texte doit garder « up to » et ne pas dire « freed ». Une formulation plus honnête que le plan (hors
   critère) serait de nommer la limite (« up to », couches partagées conservées), à décider par l'orchestrateur.
5. **Hors garantie** : docker avec le snapshotter containerd (P2 non mesurée). Si l'on ne le détecte pas, ce cas reste une limite documentée.
