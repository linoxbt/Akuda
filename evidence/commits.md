# Commit map

The recorded tests name commits of an earlier branch. The
branch `develop` holds the same commits with new IDs. This table connects them.

**Only the author, the committer and the attribution lines in the messages
changed.** The order, the dates, the files and the rest of each message are the
same. A tree hash covers every file in a commit, its name and its content, so an
equal tree hash means equal files: the code that was tested is the code on
`develop`. The recorded outputs were not edited and still show the old IDs.

"Initial commit", `200478cd66a4dac5d137d22635d353f0f64fe15d`, was not rewritten and is the same on both branches.

To check a row, run this with its two IDs. It prints the same tree hash twice:

```
git rev-parse OLD^{tree} NEW^{tree}
```

| # | Commit | Old ID | New ID | Tree hash of both |
| --- | --- | --- | --- | --- |
| 1 | Rename the project to Akuda and add the gateway policy | `355e5fb64909fa7b87d0bc4419c9d5bf1b76dae0` | `a1844f3ce3f337d284dd5565c44e9e6a5f36f509` | `6841b5e16b24be66a4874dea62a054a040184c7c` |
| 2 | Add the gateway, with write-once uploads | `445698fc9efede14fe3e0465451b1277a0dfe598` | `6ca15724e7f218ed2d6dbdfbc51c2dfb83a1acf5` | `fde2cda5b1c2ad23c3c3fd550adaa78c83b371a1` |
| 3 | Add the Postgres image and akuda-wal push and fetch | `8fde685344f45cecd88fd3e07cc47e406d3ff63c` | `d98a46cc336c77ff9e3f81951860fd34889cdcca` | `f14aec94e1bf24ec00890345f02ab3ab70af66f1` |
| 4 | Add base backups, and local tests that can use a real R2 bucket | `37ab3edf5cbd7b6c5034ead0fb153bbc03bc2734` | `049c11fcea37321b47d0a1ab917885bd8a52cf7a` | `bbdad744d4a809c63ea734e09fdb6227cefc937f` |
| 5 | Add akuda restore, to the latest state or to a time | `ceecbe9b60eaad0991498d42d9a0675a3f962444` | `c14a0e71b30062510cd633b30cd6a2fe2a4084cf` | `85e413a5e6dcf1fafe45c6bcb1fe67f841552076` |
| 6 | Add the writer and the verifier | `ca95921f31df7e4d0d023f6d7868d752e868dfdd` | `2e6385a3d92a53b0185febdfa5ae0204e3e450e5` | `1ce7211c42c0216daf1b5fce31ee7b763d62bc83` |
| 7 | Add local rehearsals of F1, F4, F5, F6, F7 and F9 | `2257654054f5e00a9550f9e815578ef82d52a64b` | `dba317b37bbec14c4f23c76ccc99b1666246c399` | `f086c66f311f8aa5adecccb025b0f1fdd76b2b2b` |
| 8 | Fix clashing ports and leftover writers in the local tests | `18e4313df5cbf360ae70ca1ee3b2a9fb0474a854` | `59779425f9fff0c0fb542443c34339df3d4de787` | `d07ef73c52d39fd450c2436425da65a3a4b7a9ee` |
| 9 | Name the missing segment when a restore ends at a gap | `db01b958f288058264db396b554787451eb59a9a` | `cdce63df54d5074aa18673432be9ac50e5e17b11` | `5672e72395b0cefd5f59cb06a387ba7a5b43639e` |
| 10 | Add the day-one tests, run on a virtax server | `13859067f29e9dcbd0a4c8b87caa210b9728da86` | `8bb0d3fa67dc5bb16a557dc9ea0ce1b31cf07920` | `7c612deea822d8e31ecc02fe66a44167ced493a3` |
| 11 | Ship a base backup and WAL from a virtax machine to R2 | `4c14f00497c62a9e15553007dd9ebdfb955f2cfc` | `b317fd6e9142ab1d146e47e8c2ebdae73987908d` | `7769e2d41f28917ea85c8688a25774da63a20ba9` |
| 12 | Restore a database on virtax, to the latest state or to a time | `3c4025f1267b2dd1510db8270f0e1549133f1c64` | `a8086ba211f54a628413948c68402afcdd5b0fa8` | `83b7b1f23525ae6bc8742268f37a89e6446b1b60` |
| 13 | Record tests with their command, commit, versions, time and exit code | `1f397f7199ca51397f58cecc86d4a5c9b24202ef` | `a3032b94d0d9df11a47447540f78972b0df8fcf9` | `d5d00a29d65448ea1b1fc765276841b181120d55` |
| 14 | Give T3 a control that works from busybox | `e7257bd7a4e263344346aff90516daeab292bd3c` | `1bf8eccd86e96fb8b805e2086f3a00a8b0fe1cff` | `ec489d2832cbac27e8afe4f35eb2fa58f48f92fa` |
| 15 | Let T5 reach its verdict | `0876a51d6f91f4817e3980895892fafb9dc829c7` | `ff8d0c0f28580c986b3e241e0298470cd4cc6791` | `3d215e427448c9e2ec9ff33cd2536bd3ed466f44` |
| 16 | Add the evidence for Phases 0, 1 and 2 | `4119b6808286c9b66ace0d9863c45194a0f2818d` | `efe65e3455dcfe20ad1ee1027e672ba681bffd1d` | `2fc957e7a9a6fd8a22d8ab9596372473661ea17f` |
| 17 | Add akuda create, the recovery kit and akuda status | `b984e4268ad4b8ea17045fd58b7e0580b65c40e0` | `6e7cb9d93a7f55f55d3d00a06281a7d024e42698` | `be4ad2ad846bac461d8f000a48e505f7ece1a3fd` |
| 18 | Keep Postgres off process 1, and let a restore outlast a gateway restart | `848824b495bc86f4fafea7a0d497570a606aa781` | `358f62bccc4f8fa7442405b60ef852f62c19e928` | `b8b7523a1857fd620f1420e7225f9120ab5eb1ac` |
| 19 | Add the evidence for Phase 3 | `04a77598b09d16853a439c3331aca28c31529f7a` | `5c57f0c0ac66086c3e305f739c4fc2746148c730` | `26c023e03e91d7f3b1da59e5a838585a8c644d95` |
| 20 | Add the guest service, akuda fork, akuda drill and akuda backup | `272b1f025eda93ae8f46f71a57df714b5735e069` | `bf7bf7f391636f8b59eacd50b3f0068edafc5ca0` | `e73e83a7859ef0b05a11b2f13d9e3fbfcd160729` |
| 21 | End the uploads that a fork inherits | `22bffc5a503a1d6ed452ac84aa1f2a4531107a47` | `d82edd9ffc83abbd04c236e25b4ea928ec82e54e` | `f878f87c967a9e6cd7bf1b98ad7ace8dc2356553` |
| 22 | Let the create test expect the port that create adds | `9201eb9bbb576529ffe3da842094eacc7777c95b` | `57fddfb44beb9908514b8cfe603b7363afd7b8d8` | `d1dcae4b37de70d3d04b9ae93a818dcc921f5dd1` |
| 23 | Let the test cleanup find copied archives and removed owners | `ba37c559e9756b3917714bc38dea86e77ac9908d` | `6478d5157e1cd58a1d5833df156c473ccd26942f` | `4620ca509c4b5535fc5e977f747b41ade12c71a0` |
| 24 | Add the evidence for Phase 4 | `c467b18dbeb266eb0fa4ed51da1f2ae2ea4ce3f7` | `b91e7bc6b52020e6b823af9ddae46822465b7a6a` | `c7dd4ae00f7cd7eef79e53e1176c7d312fc70531` |
