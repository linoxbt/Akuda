# Commit map

The recorded tests name the commit that they ran on. The history was rewritten
since, so the same commits now have other IDs and titles. This table connects
them. The recorded outputs were not edited and still show the old IDs, which are
no longer in this repo.

**The code that was tested is the code on `main`.** These things changed:

- the author, the committer and the titles, and the attribution lines in the
  messages;
- `SPEC.md`, now `docs/SPEC.md`, which lost private planning notes that say nothing about the code;
- this file, which named a deleted branch in its older versions;
- "Initial commit", which is now the one that GitHub made with this repo. It holds
  the same single file, and its date is later than those of the commits after it.

The order, the dates of the commits in the table, every other file and the rest of
each message are the same.

The last column is a hash over the names and contents of all files except
`SPEC.md` and `evidence/commits.md`. It is the same for the old and the new commit
of every row. To compute it for a new ID:

```
git ls-tree -r ID | grep -vP '\t(SPEC|evidence/commits)\.md$' | sha256sum
```

A program's own hash in an output cannot be reproduced from `main`, because Go
writes the commit ID into each program.

| # | Commit | Old ID | ID on `main` | Hash of all files but those two |
| --- | --- | --- | --- | --- |
| 1 | Define who may read and write each database's backups | `355e5fb64909fa7b87d0bc4419c9d5bf1b76dae0` | `feb62bdb761327cc0b299054481553ee91b23517` | `c45a9c0e4a247e6d7df8733d6e4f30b31edaaf9104de7207c8bb8951f1996328` |
| 2 | Add the backup gateway, which never lets a backup be overwritten | `445698fc9efede14fe3e0465451b1277a0dfe598` | `95a9e14dfefd1fc7bdc02da87bc7be8e7a0b8cfe` | `ebcd8e93dd51e80b5fcc3fa2741cf833a15d02b87a079d0390d74dd45bc7f9f6` |
| 3 | Add encrypted, continuous archiving for Postgres | `8fde685344f45cecd88fd3e07cc47e406d3ff63c` | `ae9ba818bc2daba0258d10d262dc9cacccfa0c9d` | `3c00edb5b55b8beb8c1c946e8acdbeb1cfd8386f2067edf085ccf6e95cc78ffd` |
| 4 | Add full database backups | `37ab3edf5cbd7b6c5034ead0fb153bbc03bc2734` | `97639884e61c23d092ba15f7e7a573e6f8ea769f` | `f607ec8355bb718ed15d53992912e2ca44cb19dbd0856fd6b3c82f6df0eeab1d` |
| 5 | Restore a database to its latest state or to a chosen time | `ceecbe9b60eaad0991498d42d9a0675a3f962444` | `7b41e05c6139978e39ee1beebb5e623e950b4458` | `91f7d02664748be1f2d29cbc3258daa77d49f45acbd7860c660287c2bd7e622d` |
| 6 | Measure exactly which writes a restore loses | `ca95921f31df7e4d0d023f6d7868d752e868dfdd` | `164c17a08c63018d1ed06be8374f4700f27c6bba` | `054a6378b1b8f700f2ff539b8b2302e85cc25c48c52192ac430acd491907bad4` |
| 7 | Rehearse crashes, corrupt backups and gateway outages | `2257654054f5e00a9550f9e815578ef82d52a64b` | `b796b5125795cab58b4084619abeaeb39dc12c2d` | `7c07dbec67c9f129c7508019f8bff1dbd67143c72c5cca079b403040d13322c5` |
| 8 | Keep local recovery tests from disturbing each other | `18e4313df5cbf360ae70ca1ee3b2a9fb0474a854` | `95ce16f3b0d8f90bdbb453e6cb42f38dd728a09f` | `bd8021307f253e96a4ce563bf6076e7f3c7c41e55636484e78a6e43d6caf49c3` |
| 9 | Name the missing piece when a backup has a gap | `db01b958f288058264db396b554787451eb59a9a` | `e940c2774e1ac80507c806b61b49b15f258d7b26` | `f756fc1798ad107e2b94480e82076fc763f64169d154817961fa4f16dba207da` |
| 10 | Check that virtax can keep forks and backups apart | `13859067f29e9dcbd0a4c8b87caa210b9728da86` | `163d35c595ea78f87e3b44787ca3a05c009e7c97` | `1a12d8d89a0164d6719334e0633a5e03c96d618dd6d7cd43167ab27961a494ab` |
| 11 | Back up live databases from virtax to Cloudflare R2 | `4c14f00497c62a9e15553007dd9ebdfb955f2cfc` | `2f0ee8d95466706aad6ba5c4bcb76762f429256a` | `34044bf7795eadf64e36e60c1cb7633581f1340bcb568fb118b4095dbc50e0a9` |
| 12 | Restore a lost database on virtax with one command | `3c4025f1267b2dd1510db8270f0e1549133f1c64` | `c82ad7ac6efc77d39eeb8ba5982493c29e9994f7` | `46a1a18f14210b348d4ab1dd096c8262ebc906152c93d103c165c002d5b8fd6c` |
| 13 | Make every recovery result traceable to its build | `1f397f7199ca51397f58cecc86d4a5c9b24202ef` | `96ca2299d817d13c139e3abf0bf6bc5ae961915d` | `26add4cd7c35d73b72bc94c804006d1a066478c2b5bd7c6fab6124640fba824f` |
| 14 | Strengthen the check that databases have no internet access | `e7257bd7a4e263344346aff90516daeab292bd3c` | `d9b0bdad7583f333917359c7e4b9b3fffd94e301` | `c8fdcf34ca3d259a272f8762192fb9b3d3e47ef3c45e7a1851bd13c5be9d3047` |
| 15 | Make the restart test prove that data survives | `0876a51d6f91f4817e3980895892fafb9dc829c7` | `4f6fd14e7fa269b417b68c38dabf8a935a0d900a` | `4dd580b36473175a000d115ec33a6202ff9f70032169da5a430de6ee850c41a8` |
| 16 | Publish proof that a destroyed database comes back from backup | `4119b6808286c9b66ace0d9863c45194a0f2818d` | `903fbf44813a4143b949bf86d93840557022b244` | `f3865d3ed4c909b45f1c2d6e028e36fe7799ba39e4f3ed64c08ec7238930f7cb` |
| 17 | Create databases with a recovery kit and live protection status | `b984e4268ad4b8ea17045fd58b7e0580b65c40e0` | `82e5631f8b972dadd9d682ef7620d9bacc372d54` | `fa95006079cdd2e24d37a3ac1e9045d225998e9235d1d33d2b14824c5a5253c9` |
| 18 | Ride out killed commands and gateway restarts | `848824b495bc86f4fafea7a0d497570a606aa781` | `385332c4c3f0f39e37c310e380228e38cea207c3` | `91b7894019e388f86dd81f52c0c5b1cb58fbc40abb5968469e62ae997e39810f` |
| 19 | Publish proof that databases survive crashes and gateway outages | `04a77598b09d16853a439c3331aca28c31529f7a` | `1ca85f7eb6d728ff59cd33a9881117d1b8940850` | `6e68b8bba5a7c10743d5160c985b60e18e1ae4209780c0f77341aa3ce581f7aa` |
| 20 | Add safe forks, restore drills and scheduled backups | `272b1f025eda93ae8f46f71a57df714b5735e069` | `e27b325cb68b1fce57525b8bf941b776a27a51a8` | `71551c13b78849e57f917793cdb2c9f72d117ef13be57320334f4953cd54cf1f` |
| 21 | Stop forks from inheriting their parent's uploads | `22bffc5a503a1d6ed452ac84aa1f2a4531107a47` | `481134618154a526ca24b2f8e3cbb54c0b2de30a` | `097fcb45596b371c0dab80f6befbb75d6b7a820cd6943c7ef1c8e6b5461c5744` |
| 22 | Check that a new database opens exactly one public port | `9201eb9bbb576529ffe3da842094eacc7777c95b` | `7aea19cefc99febc64f9860ed700dd92ea0149e4` | `f35c62910299d79102afd84bd607eb75c5aa5d1c55e42b789a8d6ff838130d0f` |
| 23 | Leave no test backups behind in the bucket | `ba37c559e9756b3917714bc38dea86e77ac9908d` | `2d8d2ab3d735f2e10f7165b0b8d7e0f6d001744d` | `e39363b1ccbcdf619b2d00acab76181af9bf6ba0292b5983e356e7e271df9c3e` |
| 24 | Publish proof that forks cannot touch their parent's backups | `c467b18dbeb266eb0fa4ed51da1f2ae2ea4ce3f7` | `329b12840d366f510cd488072e7f4b461a5c12f1` | `2f9ed65fb718aa4704e66241e284ea567c5492a031e9ed7f019336cec1732370` |
| 25 | Present recovery results as a scorecard | `d67b397fc479879b0c02f32503c31616367c013a` | `0f9db62d7efe048f2f69ee420b7a2ed726be25f1` | `6d67553e9160efddf347d9a1de5842b125e1a3bc2682909d519e845e9ffdd64a` |
| 26 | Bring safe forks and tested restores to main | `d5015f7412585e7e654067b89f7efe05578d4b19` | `4a1e9de4c79cd972674ab15d11f15381e5bb2364` | `6d67553e9160efddf347d9a1de5842b125e1a3bc2682909d519e845e9ffdd64a` |
| 27 | Title the scorecard Akuda | `f03f9cc5da60d9355b6dd30787bee856e07c8384` | `aa229d9849ac9b29d9fdcecb35617f030b55c5c8` | `7aee5f4194606782b307de5fb2c1548d03925af35d652500867d23346e9c153b` |
| 28 | Test a server that dies and comes back after its restore | `316ed45c4496bd4ab0c300b6434a45fc173fbab8` | `b647a1659b3964becb52f602e20c38f7a063658f` | `a32c92786a7920b8879d0dbe18373f5c3cfde892102c8f47919f3d21a93b773f` |
| 29 | Publish proof that a returning server cannot touch the new backups | `61a8344c088f09d9f6e17bb90eca42dc5801ba33` | `62167a40c46a3ceae89b761f3c5338490b01f436` | `da4acc4ec782b62ce0e8a2a28d871223029432ffd1ed3fd4f7cd96d0e0d8ac62` |
| 30 | Introduce Akuda in the README | `38aa6098adb94163eb067836745f7c5800493197` | `c6f2900e621e6c490fe925b14d944f58eed6c65f` | `4d0a838464d39cbdf20504f9ea70d098ff8fcea913a30b990e71edde3b2fe7ca` |
| 31 | Release Akuda under the MIT licence and add make verify | `caeb483ef8bba78cf20b90bacc26901e7f298627` | `d916bf0fc27c507f335060a4292585fc4a62b8c8` | `6c3dbf6450f2c6f04905c7b5f196d8f07ee35371d3cbe95d61d34ff88593e8f7` |
