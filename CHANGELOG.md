# Changelog

## [1.112.0](https://github.com/kunchenguid/no-mistakes/compare/v1.111.0...v1.112.0) (2027-01-01)


### Features

* **agentcfg:** map the antigravity model knob to agy --model ([#1926](https://github.com/kunchenguid/no-mistakes/issues/1926)) ([6ee5914](https://github.com/kunchenguid/no-mistakes/commit/6ee59147c1afff243a59b78cc71d03040ceed2d8))
* **agent:** honor Codex approval_policy config overrides ([#1989](https://github.com/kunchenguid/no-mistakes/issues/1989)) ([e532c6d](https://github.com/kunchenguid/no-mistakes/commit/e532c6da715da864fedce52a7048b361de91c6ae))
* **agent:** run Rovo Dev through the Rovo CLI ([#1925](https://github.com/kunchenguid/no-mistakes/issues/1925)) ([6f5a998](https://github.com/kunchenguid/no-mistakes/commit/6f5a998304b77c13b258dd110f6b8b64f02bdef3))
* allow disabling login-shell PATH augmentation ([#1727](https://github.com/kunchenguid/no-mistakes/issues/1727)) ([1a94ab5](https://github.com/kunchenguid/no-mistakes/commit/1a94ab5b4e7f4e644077089cfe4de36f4f3bd6fb))
* bind runs to an explicit integration remote ([#1733](https://github.com/kunchenguid/no-mistakes/issues/1733)) ([0a283bf](https://github.com/kunchenguid/no-mistakes/commit/0a283bfbfa48b901cfe4f8488398b6babaabf75b))
* **cli:** add read-only JSON export of stored run facts ([#1729](https://github.com/kunchenguid/no-mistakes/issues/1729)) ([375ee59](https://github.com/kunchenguid/no-mistakes/commit/375ee5924d228c093e8847d7a6d2ee1b5b08b635))
* **cli:** add read-only PR appendix verification ([#1748](https://github.com/kunchenguid/no-mistakes/issues/1748)) ([e4ab9d4](https://github.com/kunchenguid/no-mistakes/commit/e4ab9d447fe642baae20a2adbe3756bd2134484a))
* **cli:** offer a guest PR profile when init registers a fork ([#1963](https://github.com/kunchenguid/no-mistakes/issues/1963)) ([c674000](https://github.com/kunchenguid/no-mistakes/commit/c6740007f5b26c3759fad6aaadcfca513a0de8f5))
* **config:** add path-scoped and file-backed Test guidance ([#1765](https://github.com/kunchenguid/no-mistakes/issues/1765)) ([3d2d4bf](https://github.com/kunchenguid/no-mistakes/commit/3d2d4bfc9f08a41498ff9997a6e560ac4f4c90fa))
* **config:** let an operator keep test evidence off pull requests ([#1944](https://github.com/kunchenguid/no-mistakes/issues/1944)) ([86d69ce](https://github.com/kunchenguid/no-mistakes/commit/86d69cec0140abddbb09e0b561b510cb1ba36238))
* **daemon:** add daemon.service_manager to opt out of the managed service ([#1940](https://github.com/kunchenguid/no-mistakes/issues/1940)) ([e6bd40b](https://github.com/kunchenguid/no-mistakes/commit/e6bd40b4610c63bd53414654b071f6cec9357b51))
* **daemon:** expire stale agent waits ([#1868](https://github.com/kunchenguid/no-mistakes/issues/1868)) ([a409f1e](https://github.com/kunchenguid/no-mistakes/commit/a409f1eb5702f7a714c64d5e323349fdfbc24fd7))
* **daemon:** let rerun resume from the failed step behind a same-SHA fence ([#1861](https://github.com/kunchenguid/no-mistakes/issues/1861)) ([3551813](https://github.com/kunchenguid/no-mistakes/commit/355181372f24b5d9ecefeafe4349693fc485bb2f))
* **eval:** add gold label provenance and adjudication ([#1791](https://github.com/kunchenguid/no-mistakes/issues/1791)) ([1aaa31d](https://github.com/kunchenguid/no-mistakes/commit/1aaa31d5d171c542f09acd6d506881447fc9f177))
* pin reviewer selection independently for each run ([#1635](https://github.com/kunchenguid/no-mistakes/issues/1635)) ([65042c3](https://github.com/kunchenguid/no-mistakes/commit/65042c39f7f0be0283db0d3e956b81db8a517a44))
* **pipeline:** add ci.report_only_checks for non-required CI checks ([#1946](https://github.com/kunchenguid/no-mistakes/issues/1946)) ([fea8a93](https://github.com/kunchenguid/no-mistakes/commit/fea8a930c993f1782743e4e3656b378e3f0d1805))
* **pipeline:** add opt-in rebase.signoff for merge integration commits ([#1871](https://github.com/kunchenguid/no-mistakes/issues/1871)) ([007b90b](https://github.com/kunchenguid/no-mistakes/commit/007b90beec5604c6f043ed3a52b725048b12d31b))
* **pipeline:** add remote-only CI repair verification ([#1785](https://github.com/kunchenguid/no-mistakes/issues/1785)) ([#1824](https://github.com/kunchenguid/no-mistakes/issues/1824)) ([7040139](https://github.com/kunchenguid/no-mistakes/commit/704013910b5cf954be8ffd77a6a7a9e681541b98))
* **pipeline:** add review.prepare to prepare dependencies before the first fix turn ([#1803](https://github.com/kunchenguid/no-mistakes/issues/1803)) ([af4b61f](https://github.com/kunchenguid/no-mistakes/commit/af4b61fb999e0ba4abd19af6270f51b8573e3c9b))
* **pipeline:** deliver immutable caller restrictions to every agent turn ([#1731](https://github.com/kunchenguid/no-mistakes/issues/1731)) ([c4a98b2](https://github.com/kunchenguid/no-mistakes/commit/c4a98b2c81d2f238cde1291f9b2cca9e8a43df8f))
* **pipeline:** format Review and Test fixer files before verification ([#1966](https://github.com/kunchenguid/no-mistakes/issues/1966)) ([e3df839](https://github.com/kunchenguid/no-mistakes/commit/e3df839d43b04122fcdddf32748158ec818e5e3c))
* **pipeline:** reserve publication for declared external gates ([#1730](https://github.com/kunchenguid/no-mistakes/issues/1730)) ([d49875b](https://github.com/kunchenguid/no-mistakes/commit/d49875b02099f1f28292c3a7271cdcd84b319d46))
* **pipeline:** show failed step and error line in CI check findings ([#1992](https://github.com/kunchenguid/no-mistakes/issues/1992)) ([87dd385](https://github.com/kunchenguid/no-mistakes/commit/87dd385007b1ae067c8587094df8bbc6092edadc))
* **pipeline:** surface review-bot comments before all CI checks finish ([#1832](https://github.com/kunchenguid/no-mistakes/issues/1832)) ([2886a95](https://github.com/kunchenguid/no-mistakes/commit/2886a95b0033b3cf8ce3ca5aade99d0e6196b104))
* **pr:** apply fresh supplied text to existing pull requests ([#1763](https://github.com/kunchenguid/no-mistakes/issues/1763)) ([d52bba2](https://github.com/kunchenguid/no-mistakes/commit/d52bba2c0a3b666e87a77ae9c53f9b5bec83a24c))
* **pr:** check drafted PR titles with a repository command before publishing ([#1881](https://github.com/kunchenguid/no-mistakes/issues/1881)) ([352483c](https://github.com/kunchenguid/no-mistakes/commit/352483cf6ae7087a83cbdbac9faea4eb8b396831))
* **scm:** read GitHub Copilot pull request reviews in CI monitor ([#1810](https://github.com/kunchenguid/no-mistakes/issues/1810)) ([ecb10b6](https://github.com/kunchenguid/no-mistakes/commit/ecb10b6273c98c0a5634bc03772adcb5dd895dd8))
* **test:** give the Test agent its own environment values ([#1988](https://github.com/kunchenguid/no-mistakes/issues/1988)) ([a11713f](https://github.com/kunchenguid/no-mistakes/commit/a11713f04f03941e0ec6649b27e28934f6370be5))


### Bug Fixes

* **agent:** allow authentic backing Git metadata reads ([#1720](https://github.com/kunchenguid/no-mistakes/issues/1720)) ([c86ee79](https://github.com/kunchenguid/no-mistakes/commit/c86ee79a2be38400cab93de69d6ec343aafab891))
* **agent:** recognize Codex usage limits for reviewer fallback\n\nLast-resort port of [#1841](https://github.com/kunchenguid/no-mistakes/issues/1841) by [@siddvrth](https://github.com/siddvrth), rebased onto main after [#1918](https://github.com/kunchenguid/no-mistakes/issues/1918).\n\nCo-authored-by: siddvrth &lt;151098240+siddvrth@users.noreply.github.com&gt; ([#1922](https://github.com/kunchenguid/no-mistakes/issues/1922)) ([e5605df](https://github.com/kunchenguid/no-mistakes/commit/e5605df12c4e9b37fe83164b1c976cf98e6a8276))
* **agent:** refuse Claude turns that lose their background work ([#1960](https://github.com/kunchenguid/no-mistakes/issues/1960)) ([568573b](https://github.com/kunchenguid/no-mistakes/commit/568573baacc52393a20fc2b21b5e52acac64a365))
* **agent:** treat Pi's Codex usage-limit error as quota exhaustion ([#1918](https://github.com/kunchenguid/no-mistakes/issues/1918)) ([d092529](https://github.com/kunchenguid/no-mistakes/commit/d092529d54736f2ee2f033bb132d5e069b120c19))
* **bitbucket:** accept ssh.bitbucket.org scp-style remotes ([#1822](https://github.com/kunchenguid/no-mistakes/issues/1822)) ([6d47b8f](https://github.com/kunchenguid/no-mistakes/commit/6d47b8f484eff094e30f6c1c0afdb7a497e83c74))
* **bitbucket:** populate PR base branch and support live base lookup ([#1928](https://github.com/kunchenguid/no-mistakes/issues/1928)) ([baebfb3](https://github.com/kunchenguid/no-mistakes/commit/baebfb369ed4a4a92311d230d4809945140a1b7a))
* **branchsync:** allow custody recovery for runs that failed before any step ([#1898](https://github.com/kunchenguid/no-mistakes/issues/1898)) ([0c3b37b](https://github.com/kunchenguid/no-mistakes/commit/0c3b37bd46e0b03c7d73da52e0bdd78fc895cd53))
* **branchsync:** only offer adopt_published when the gate lane qualifies ([#1939](https://github.com/kunchenguid/no-mistakes/issues/1939)) ([d9085c1](https://github.com/kunchenguid/no-mistakes/commit/d9085c162c89a8233cf58fc0f27909c2ba6a9064))
* **branchsync:** stop advertising a custody recovery that refuses an unverified head ([#1902](https://github.com/kunchenguid/no-mistakes/issues/1902)) ([5a0b435](https://github.com/kunchenguid/no-mistakes/commit/5a0b4357625d4aad57e413ea0e4b0ce04ae89891))
* **cli:** combine repeated --skip flags ([#1986](https://github.com/kunchenguid/no-mistakes/issues/1986)) ([6db5eaf](https://github.com/kunchenguid/no-mistakes/commit/6db5eaf94280c9bfb38efb87459f98edac501586))
* **cli:** count only automatic rounds in the auto-fix status label ([#1910](https://github.com/kunchenguid/no-mistakes/issues/1910)) ([753a0f6](https://github.com/kunchenguid/no-mistakes/commit/753a0f60df97b01218b45e3bbac7c0c1418b3165))
* **cli:** keep status readable during SQLite writes ([#1726](https://github.com/kunchenguid/no-mistakes/issues/1726)) ([d950c61](https://github.com/kunchenguid/no-mistakes/commit/d950c619e3b90833f423b62848797116ac4ee604))
* **cli:** preserve custom waits in AXI reattach hints ([#1724](https://github.com/kunchenguid/no-mistakes/issues/1724)) ([8f46803](https://github.com/kunchenguid/no-mistakes/commit/8f468031bccde2960449b4e24341f1a68f46ad4c))
* **config:** stop echoing invalid effort values in errors ([#1938](https://github.com/kunchenguid/no-mistakes/issues/1938)) ([cb0b35b](https://github.com/kunchenguid/no-mistakes/commit/cb0b35b592907664716ad0a6b683fce900d9f0cf))
* **config:** truncate fix summaries to fit the commit subject cap ([#1782](https://github.com/kunchenguid/no-mistakes/issues/1782)) ([ab82c7a](https://github.com/kunchenguid/no-mistakes/commit/ab82c7a7db5d9f7eeec5d59e352ede2b939b5ca5))
* **daemon:** continue a pushed run's failed PR or CI step with axi retry ([#1783](https://github.com/kunchenguid/no-mistakes/issues/1783)) ([35850db](https://github.com/kunchenguid/no-mistakes/commit/35850dbd9bca4f0a2741c3e7b1395462c208f581))
* **daemon:** disable Windows task battery and execution-time limits ([#1715](https://github.com/kunchenguid/no-mistakes/issues/1715)) ([474a2d3](https://github.com/kunchenguid/no-mistakes/commit/474a2d3d7a68ecfec2e781c13f34cf2169bc504c))
* **daemon:** remove leftover run worktrees that hold read-only directories ([#1943](https://github.com/kunchenguid/no-mistakes/issues/1943)) ([4a60b18](https://github.com/kunchenguid/no-mistakes/commit/4a60b1800e7e85f9337ee2c6b632b53e0a0a2f7c))
* discover intent in the caller's configured account home ([#1721](https://github.com/kunchenguid/no-mistakes/issues/1721)) ([eb3d604](https://github.com/kunchenguid/no-mistakes/commit/eb3d604922aad052f0e201775b56208861c02f08))
* **eval:** account for fix selections across review rounds ([#1826](https://github.com/kunchenguid/no-mistakes/issues/1826)) ([e31ad81](https://github.com/kunchenguid/no-mistakes/commit/e31ad816b9c0327255d7be9078c19234b5844e01))
* **gate:** reconcile private mirrors after upstream file deletions ([#1725](https://github.com/kunchenguid/no-mistakes/issues/1725)) ([af6b517](https://github.com/kunchenguid/no-mistakes/commit/af6b5179234122aa0d68ebb8797055e4f38fdf0d))
* **github:** keep stderr warnings out of CI JSON responses ([#1754](https://github.com/kunchenguid/no-mistakes/issues/1754)) ([7f7f572](https://github.com/kunchenguid/no-mistakes/commit/7f7f5720d520526577ae94093b8706974fd25403))
* **git:** keep Windows drive-letter gate dirs in the managed hooks ([#1933](https://github.com/kunchenguid/no-mistakes/issues/1933)) ([b691015](https://github.com/kunchenguid/no-mistakes/commit/b691015d0c36b8361b9c0c2b23c92d6bc5132b02))
* **git:** verify gate identity before configuration writes ([#1719](https://github.com/kunchenguid/no-mistakes/issues/1719)) ([91ee9b6](https://github.com/kunchenguid/no-mistakes/commit/91ee9b69c67b8b58bf39dd5f634fd4b8764f1bac))
* **intent:** read Rovo Dev sessions in the format the CLI actually writes ([#1924](https://github.com/kunchenguid/no-mistakes/issues/1924)) ([99e7e41](https://github.com/kunchenguid/no-mistakes/commit/99e7e41f16a14e9a7e9d28c34752eaf2c0e8d6a9))
* offer safe custody recovery for unpinned terminal heads ([#1823](https://github.com/kunchenguid/no-mistakes/issues/1823)) ([e59b9a1](https://github.com/kunchenguid/no-mistakes/commit/e59b9a1d37cda4ca5a96eee3e884d97ba6a73dfd))
* **pipeline:** bind GitHub PRs to the successfully pushed commit ([#1722](https://github.com/kunchenguid/no-mistakes/issues/1722)) ([35cf603](https://github.com/kunchenguid/no-mistakes/commit/35cf6039b8b95b26e6823875a4226783f1a9fc92))
* **pipeline:** honor Git signing when rewriting agent commits ([#1811](https://github.com/kunchenguid/no-mistakes/issues/1811)) ([f96e121](https://github.com/kunchenguid/no-mistakes/commit/f96e121a0ff2c8ec88f905b1c5e6db6202464a3b))
* **pipeline:** include pre-push hook stdout in push failure errors ([#1775](https://github.com/kunchenguid/no-mistakes/issues/1775)) ([67c4cfa](https://github.com/kunchenguid/no-mistakes/commit/67c4cfa2c21c5fc212dd9d2ded57b4e9beca7e61))
* **pipeline:** preserve submitter identity in pipeline commits ([#1728](https://github.com/kunchenguid/no-mistakes/issues/1728)) ([823a4ee](https://github.com/kunchenguid/no-mistakes/commit/823a4ee6a95d1c2e0879f5f94d18bdb039c32e34))
* **pipeline:** publish GitLab PR bodies with LF line endings ([#1796](https://github.com/kunchenguid/no-mistakes/issues/1796)) ([1744121](https://github.com/kunchenguid/no-mistakes/commit/1744121c6882e4b00c2bd18239e41c272f521b61))
* **pipeline:** quote Go test timeouts and redact credentials in CI failure details ([#1993](https://github.com/kunchenguid/no-mistakes/issues/1993)) ([91b8a3e](https://github.com/kunchenguid/no-mistakes/commit/91b8a3ece77878341fd9c3c81c169eeafb02dfb9))
* **pipeline:** run long Test-agent commands in the foreground ([#1743](https://github.com/kunchenguid/no-mistakes/issues/1743)) ([ae5285f](https://github.com/kunchenguid/no-mistakes/commit/ae5285f93c6769866ee1ef2176564d302d1c9a64))
* **pipeline:** tell the Test fix turn to end background work before returning ([#1857](https://github.com/kunchenguid/no-mistakes/issues/1857)) ([6a9441b](https://github.com/kunchenguid/no-mistakes/commit/6a9441bc24e4c0bcf90c3a8a653d1be4bb174bcc))
* **pipeline:** wait for owned PR updates to settle ([#1718](https://github.com/kunchenguid/no-mistakes/issues/1718)) ([36c1de7](https://github.com/kunchenguid/no-mistakes/commit/36c1de76d493f33d92dc646d08513660c0d106be))
* recover branch custody after interrupted CI (port of [#1570](https://github.com/kunchenguid/no-mistakes/issues/1570)) ([#1742](https://github.com/kunchenguid/no-mistakes/issues/1742)) ([1cde687](https://github.com/kunchenguid/no-mistakes/commit/1cde687d426657351396898e4cb277c1e6a22050))
* **safepath:** redact the account name in Nix per-user paths ([#1937](https://github.com/kunchenguid/no-mistakes/issues/1937)) ([f0d6a36](https://github.com/kunchenguid/no-mistakes/commit/f0d6a369267472a5e27cf3935afea0455cf74edd))
* **scm:** find tea's config in ~/Library/Application Support on macOS ([#1923](https://github.com/kunchenguid/no-mistakes/issues/1923)) ([43408cd](https://github.com/kunchenguid/no-mistakes/commit/43408cd3bc00be2823c91d95a8470ad1adfea563))
* **scm:** include sanitized gh stderr in PR head lookup errors ([#1863](https://github.com/kunchenguid/no-mistakes/issues/1863)) ([21e8997](https://github.com/kunchenguid/no-mistakes/commit/21e899784b6319ed095f184aa8e812c9bb7ee26c))
* scope truncated command log hints to the run ([#1895](https://github.com/kunchenguid/no-mistakes/issues/1895)) ([d456048](https://github.com/kunchenguid/no-mistakes/commit/d456048c1197ffaa201b7c22a6c6f29decdc2461))
* **shellenv:** scope macOS native completion inspection to its process group ([#1753](https://github.com/kunchenguid/no-mistakes/issues/1753)) ([63c0182](https://github.com/kunchenguid/no-mistakes/commit/63c01829173f45ba3c755beaa64930244aec924e))
* **skill:** prefer blocking waits over status polling ([#1716](https://github.com/kunchenguid/no-mistakes/issues/1716)) ([32438b9](https://github.com/kunchenguid/no-mistakes/commit/32438b96c4252b15e3b2cd1a16131f70b75ae1f3))

## [1.111.0](https://github.com/kunchenguid/no-mistakes/compare/v1.110.0...v1.111.0) (2026-11-05)


### Features

* **daemon:** add update --when-idle with deferred daemon restart ([#1697](https://github.com/kunchenguid/no-mistakes/issues/1697)) ([90ff92e](https://github.com/kunchenguid/no-mistakes/commit/90ff92e6371fa21250efecabba52af52a76e0356))
* **pipeline:** support configurable links to local test evidence ([#1713](https://github.com/kunchenguid/no-mistakes/issues/1713)) ([c5d9830](https://github.com/kunchenguid/no-mistakes/commit/c5d983030f967f903eaaa45d1093b63d9a4cd4e4))
* **pipeline:** upload GitLab evidence images and configure storage ([#1705](https://github.com/kunchenguid/no-mistakes/issues/1705)) ([8295a55](https://github.com/kunchenguid/no-mistakes/commit/8295a5594ef879edc14235ac51de76b919b8c29c))


### Bug Fixes

* **intent:** ground inferred intent in the current branch change ([#1709](https://github.com/kunchenguid/no-mistakes/issues/1709)) ([8736a7a](https://github.com/kunchenguid/no-mistakes/commit/8736a7a7bf7286f33a572745df1538c5910ae0bc))
* **pipeline:** apply shared subject budget to CI repair prompts ([#1710](https://github.com/kunchenguid/no-mistakes/issues/1710)) ([78a5851](https://github.com/kunchenguid/no-mistakes/commit/78a58515fb2e8b761295f1c27bec35dff5ca924c))
* **pipeline:** keep declined and unfinished CI repairs unpublished ([#1714](https://github.com/kunchenguid/no-mistakes/issues/1714)) ([ed70eef](https://github.com/kunchenguid/no-mistakes/commit/ed70eef70f54c8bf692721bb921f396963100370))
* **pipeline:** tell the test agent to read environment variables by name ([#1712](https://github.com/kunchenguid/no-mistakes/issues/1712)) ([4d7333f](https://github.com/kunchenguid/no-mistakes/commit/4d7333f3cae2ed7bb271cb69d0e1d4e6d13280cf))

## [1.110.0](https://github.com/kunchenguid/no-mistakes/compare/v1.109.0...v1.110.0) (2026-11-04)


### Features

* **cli:** add --pr-title and --pr-body-file to axi run and rerun ([#1700](https://github.com/kunchenguid/no-mistakes/issues/1700)) ([08a7e0d](https://github.com/kunchenguid/no-mistakes/commit/08a7e0d2b1ba3fc36eab03bba3355f13277b522a))
* **cli:** add read-only branch publication snapshots ([#1321](https://github.com/kunchenguid/no-mistakes/issues/1321)) ([11947ea](https://github.com/kunchenguid/no-mistakes/commit/11947ea77b4b8ab8c9402eac689d07b1bcb6ee26))
* **cli:** add standalone skill install command ([#1695](https://github.com/kunchenguid/no-mistakes/issues/1695)) ([18374c3](https://github.com/kunchenguid/no-mistakes/commit/18374c36079ea69a8b478d96d94e86e04a3c79b9))


### Bug Fixes

* **agent:** tell every pipeline agent to only add new commits ([#1703](https://github.com/kunchenguid/no-mistakes/issues/1703)) ([c67c8ae](https://github.com/kunchenguid/no-mistakes/commit/c67c8aec74fc6626d4ce2e306f42f41a89778550)), closes [#642](https://github.com/kunchenguid/no-mistakes/issues/642)

## [1.109.0](https://github.com/kunchenguid/no-mistakes/compare/v1.108.0...v1.109.0) (2026-11-03)


### Features

* **config:** add opt-in ci.instructions for the CI fixer prompt ([#1683](https://github.com/kunchenguid/no-mistakes/issues/1683)) ([61e8c69](https://github.com/kunchenguid/no-mistakes/commit/61e8c69ab4692b5487d87ec93839429add3a7f6b)), closes [#1609](https://github.com/kunchenguid/no-mistakes/issues/1609)
* **review:** add an opt-in total fix-round limit ([#1677](https://github.com/kunchenguid/no-mistakes/issues/1677)) ([67ccc02](https://github.com/kunchenguid/no-mistakes/commit/67ccc0299f049009463338fbaa586b2d23d8c350))


### Bug Fixes

* **branchsync:** offer keep-local recovery when a verified head is pinned ([#1692](https://github.com/kunchenguid/no-mistakes/issues/1692)) ([bb20a71](https://github.com/kunchenguid/no-mistakes/commit/bb20a71e709e9de4c1facd203b05666b60960b59))


### Performance Improvements

* **db:** index run history lookups ([#1685](https://github.com/kunchenguid/no-mistakes/issues/1685)) ([d6e52a7](https://github.com/kunchenguid/no-mistakes/commit/d6e52a7acc93a1ffa9a634f7ae8a13b79a25e730))

## [1.108.0](https://github.com/kunchenguid/no-mistakes/compare/v1.107.1...v1.108.0) (2026-11-02)


### Features

* **config:** per-repository review_agents in repository_overrides ([#1661](https://github.com/kunchenguid/no-mistakes/issues/1661)) ([fe171ea](https://github.com/kunchenguid/no-mistakes/commit/fe171eaa2ae29babdd81ec7fafd6614f89333bfd))

## [1.107.1](https://github.com/kunchenguid/no-mistakes/compare/v1.107.0...v1.107.1) (2026-11-01)


### Bug Fixes

* **gate:** recognize rewritten-remote recovery anchors ([#1676](https://github.com/kunchenguid/no-mistakes/issues/1676)) ([ab78186](https://github.com/kunchenguid/no-mistakes/commit/ab78186df44a2b92c756cd3f62153b031290872b))
* **pipeline:** prohibit CI repair agents from watching CI runs ([#1675](https://github.com/kunchenguid/no-mistakes/issues/1675)) ([181cea7](https://github.com/kunchenguid/no-mistakes/commit/181cea73fc71f961935ff223e1677b9b5cff6e36))

## [1.107.0](https://github.com/kunchenguid/no-mistakes/compare/v1.106.1...v1.107.0) (2026-11-01)


### Features

* **pipeline:** add trusted intent checks and structured PR briefs ([#1649](https://github.com/kunchenguid/no-mistakes/issues/1649)) ([6c2fd84](https://github.com/kunchenguid/no-mistakes/commit/6c2fd84e957d49684e1f9d06d5ec08081e2e2351))


### Bug Fixes

* **agent:** end a Claude turn that stays open after its result ([#1673](https://github.com/kunchenguid/no-mistakes/issues/1673)) ([a768d1b](https://github.com/kunchenguid/no-mistakes/commit/a768d1b24ac2e75ac214c0ee612af2cd2edfe6d5)), closes [#1659](https://github.com/kunchenguid/no-mistakes/issues/1659)
* **pipeline:** keep published Intent on pr.update_text keep fallbacks ([#1671](https://github.com/kunchenguid/no-mistakes/issues/1671)) ([d3dc208](https://github.com/kunchenguid/no-mistakes/commit/d3dc208c5d7fff7733da4e560cc31e19839dce5e))
* **pipeline:** stop blaming gh version for unrelated CI check read failures ([#1672](https://github.com/kunchenguid/no-mistakes/issues/1672)) ([37faaf0](https://github.com/kunchenguid/no-mistakes/commit/37faaf0b8895dc9cb380dc3b68599afea19e1f37))

## [1.106.1](https://github.com/kunchenguid/no-mistakes/compare/v1.106.0...v1.106.1) (2026-10-31)


### Bug Fixes

* **agent:** make Pi structured-output schemas strict-valid ([#1665](https://github.com/kunchenguid/no-mistakes/issues/1665)) ([cb90f1d](https://github.com/kunchenguid/no-mistakes/commit/cb90f1d26b6b9dd9146b9380889e086d665b54ac))

## [1.106.0](https://github.com/kunchenguid/no-mistakes/compare/v1.105.0...v1.106.0) (2026-10-31)


### Features

* **cli:** add init --skip-user-skill flag ([#1662](https://github.com/kunchenguid/no-mistakes/issues/1662)) ([a17529d](https://github.com/kunchenguid/no-mistakes/commit/a17529d735000869beee5f13f863fc220b1d6d61))
* **scm:** support CodeRabbit reviews on GitLab and GHES ([#1628](https://github.com/kunchenguid/no-mistakes/issues/1628)) ([e0815ec](https://github.com/kunchenguid/no-mistakes/commit/e0815ec07e5ca2a85aec3c7a85ad29ea02306dbd))


### Bug Fixes

* **branchsync:** recover when the local head already carries preserved work held only in the gate ([#1487](https://github.com/kunchenguid/no-mistakes/issues/1487)) ([2ae13f7](https://github.com/kunchenguid/no-mistakes/commit/2ae13f71aa0ee007ce694e8ef21029c9e2ccc9a4))
* **shellenv:** re-probe owned children before rejecting Test completion ([#1664](https://github.com/kunchenguid/no-mistakes/issues/1664)) ([a333382](https://github.com/kunchenguid/no-mistakes/commit/a333382a31d3739c847fc777c56c0453057d191f))

## [1.105.0](https://github.com/kunchenguid/no-mistakes/compare/v1.104.0...v1.105.0) (2026-10-30)


### Features

* **pipeline:** add pr.update_text keep mode to preserve PR title and narrative ([#1654](https://github.com/kunchenguid/no-mistakes/issues/1654)) ([4626813](https://github.com/kunchenguid/no-mistakes/commit/46268130ed88c184436bb7f51679a7cc9e7c17bb))


### Bug Fixes

* **daemon:** keep the Windows daemon console-less at logon ([#1657](https://github.com/kunchenguid/no-mistakes/issues/1657)) ([3ef3bde](https://github.com/kunchenguid/no-mistakes/commit/3ef3bde04915bcdf6ae716df8caa6da0dd98bb3a))
* **pipeline:** bound the Test evidence turn's completion and state its budget ([#1658](https://github.com/kunchenguid/no-mistakes/issues/1658)) ([1144220](https://github.com/kunchenguid/no-mistakes/commit/1144220a931a558d45d6895914d4635a0565b8a3)), closes [#1576](https://github.com/kunchenguid/no-mistakes/issues/1576)

## [1.104.0](https://github.com/kunchenguid/no-mistakes/compare/v1.103.0...v1.104.0) (2026-10-29)


### Features

* add opt-in handoff for green CI monitors ([#1518](https://github.com/kunchenguid/no-mistakes/issues/1518)) ([02144b0](https://github.com/kunchenguid/no-mistakes/commit/02144b005064e825485b39d03d718a0047c622f6))
* **cli:** add axi rounds to export per-round findings and decisions ([#1650](https://github.com/kunchenguid/no-mistakes/issues/1650)) ([7c88a31](https://github.com/kunchenguid/no-mistakes/commit/7c88a31a5513a7dd1d1f3cba28479623b2e3fbd4))
* **forgecontext:** select a signed-in gh login per repository owner ([#1652](https://github.com/kunchenguid/no-mistakes/issues/1652)) ([69918d7](https://github.com/kunchenguid/no-mistakes/commit/69918d7f3e744a4c848c1b49843327c68a8a63bb))


### Bug Fixes

* **daemon:** preserve telemetry opt-out in managed services ([#1644](https://github.com/kunchenguid/no-mistakes/issues/1644)) ([7537785](https://github.com/kunchenguid/no-mistakes/commit/7537785a0df9e8111a8dcf8b8d0b688dedadfee7))
* **pipeline:** retain CI fix-agent crash diagnostics after checks pass ([#1642](https://github.com/kunchenguid/no-mistakes/issues/1642)) ([3bf6783](https://github.com/kunchenguid/no-mistakes/commit/3bf6783380a2aa58359c0d83d5cce8cf15f22ab4))

## [1.103.0](https://github.com/kunchenguid/no-mistakes/compare/v1.102.1...v1.103.0) (2026-10-28)


### Features

* **agent:** add explicit reviewer quota fallback chains ([#1634](https://github.com/kunchenguid/no-mistakes/issues/1634)) ([f2a99ec](https://github.com/kunchenguid/no-mistakes/commit/f2a99ec90167a4e173f6e5098224091701a50251))
* **pipeline:** support expanded PR testing evidence ([#1632](https://github.com/kunchenguid/no-mistakes/issues/1632)) ([15ff6d8](https://github.com/kunchenguid/no-mistakes/commit/15ff6d8c21cd8f7df088219aef9ad3fc450b9b87))


### Bug Fixes

* **agent:** preserve completed results after wait delay ([#1637](https://github.com/kunchenguid/no-mistakes/issues/1637)) ([e758a76](https://github.com/kunchenguid/no-mistakes/commit/e758a76f58e2f36a902c119c8220625622ee0936))
* **pipeline:** prevent ignore patterns from bypassing trusted review ([#1640](https://github.com/kunchenguid/no-mistakes/issues/1640)) ([4bdc121](https://github.com/kunchenguid/no-mistakes/commit/4bdc12107669d6ad6e8bac19118d17496d69654d))
* **pipeline:** respect intent in Test and Document repairs ([#1638](https://github.com/kunchenguid/no-mistakes/issues/1638)) ([acf0b3e](https://github.com/kunchenguid/no-mistakes/commit/acf0b3e9b5c6db66ad1330d085c94e179394a4e7))
* **scm:** accept configured GitLab MR web hosts ([#1639](https://github.com/kunchenguid/no-mistakes/issues/1639)) ([91afff1](https://github.com/kunchenguid/no-mistakes/commit/91afff1a10d919dce7ed80f6ca1e75c52e6923f4))

## [1.102.1](https://github.com/kunchenguid/no-mistakes/compare/v1.102.0...v1.102.1) (2026-10-27)


### Bug Fixes

* **gate:** never rewrite another no-mistakes home's gate remote on init ([#1625](https://github.com/kunchenguid/no-mistakes/issues/1625)) ([9762fbd](https://github.com/kunchenguid/no-mistakes/commit/9762fbdfc808f7128782fdc4f61ab050f9fcb6b5))
* **pipeline:** redact run worktree paths in the PR body ([#1623](https://github.com/kunchenguid/no-mistakes/issues/1623)) ([8f3bbe4](https://github.com/kunchenguid/no-mistakes/commit/8f3bbe4f8c6689fac50edace35cb539788c9897c))

## [1.102.0](https://github.com/kunchenguid/no-mistakes/compare/v1.101.0...v1.102.0) (2026-10-26)


### Features

* **config:** accept machine-local test.instructions in repository_overrides (port of [#1481](https://github.com/kunchenguid/no-mistakes/issues/1481)) ([#1618](https://github.com/kunchenguid/no-mistakes/issues/1618)) ([30d9ec2](https://github.com/kunchenguid/no-mistakes/commit/30d9ec2e67552a5dd8b863474dcfb9788bdff7a7))


### Bug Fixes

* **evidence:** redact run worktree paths in published text evidence ([#1612](https://github.com/kunchenguid/no-mistakes/issues/1612)) ([52b832e](https://github.com/kunchenguid/no-mistakes/commit/52b832e997b2a5833eca192541a3d6378823f8f9))
* **pipeline:** disable rerere for the rebase step's own rebase and merge ([#1613](https://github.com/kunchenguid/no-mistakes/issues/1613)) ([c173449](https://github.com/kunchenguid/no-mistakes/commit/c17344946827e40129e1a003a05891a65e2bd1f1))
* **pipeline:** record axi --instructions as driver guidance, not a user decision (port of [#1510](https://github.com/kunchenguid/no-mistakes/issues/1510)) ([#1617](https://github.com/kunchenguid/no-mistakes/issues/1617)) ([e8189a8](https://github.com/kunchenguid/no-mistakes/commit/e8189a86f1515b20cf8ad5db5429e054ff880c04))
* **pipeline:** require fresh CI failures before repair (port of [#1483](https://github.com/kunchenguid/no-mistakes/issues/1483)) ([#1619](https://github.com/kunchenguid/no-mistakes/issues/1619)) ([f0c91d3](https://github.com/kunchenguid/no-mistakes/commit/f0c91d3f4a7e382cf6946c44a61e757225e70ef9))
* **pipeline:** stop early when skipping review prevents push ([#1606](https://github.com/kunchenguid/no-mistakes/issues/1606)) ([2f6b7a1](https://github.com/kunchenguid/no-mistakes/commit/2f6b7a13340db91367a35c8cd7f1915a1ff2f271))
* **scm:** drop jobless cancelled workflow runs superseded by a later same-head run ([#1610](https://github.com/kunchenguid/no-mistakes/issues/1610)) ([dac5a6f](https://github.com/kunchenguid/no-mistakes/commit/dac5a6f74ad6918d948644c768408f96be98126d))

## [1.101.0](https://github.com/kunchenguid/no-mistakes/compare/v1.100.2...v1.101.0) (2026-10-25)


### Features

* **cli:** accept file and stdin input for axi respond ([#1509](https://github.com/kunchenguid/no-mistakes/issues/1509)) ([61e0a91](https://github.com/kunchenguid/no-mistakes/commit/61e0a91a537d943ca34ca2d33859aef6f9db95e6))
* **config:** support a global PR appendix default ([#1601](https://github.com/kunchenguid/no-mistakes/issues/1601)) ([ce5df06](https://github.com/kunchenguid/no-mistakes/commit/ce5df06ff9557ab9dae5ebe4fcac2df2cccf5424))
* **daemon:** add optional concurrent run limit with FIFO queue ([#1598](https://github.com/kunchenguid/no-mistakes/issues/1598)) ([51e9d94](https://github.com/kunchenguid/no-mistakes/commit/51e9d944c636462cd56d41e5ac2100aa7dc9be72))
* **pipeline:** add optional CodeRabbit pre-merge review gate ([#1599](https://github.com/kunchenguid/no-mistakes/issues/1599)) ([ad48863](https://github.com/kunchenguid/no-mistakes/commit/ad488634d31bb3bfbff6de2f12e824e958a85e8a))


### Bug Fixes

* **agent:** handle Codex provider schema incompatibility ([#1589](https://github.com/kunchenguid/no-mistakes/issues/1589)) ([8a78c40](https://github.com/kunchenguid/no-mistakes/commit/8a78c40ff1a3b44e7953d643d3bad7b2fe95aaee))
* **agent:** retry transient network failures without HTTP status ([#1592](https://github.com/kunchenguid/no-mistakes/issues/1592)) ([883dcf6](https://github.com/kunchenguid/no-mistakes/commit/883dcf657c9791c1383bd8845706c0fb5affc806))
* **cli:** omit Go setup from CI workflows without a root go.mod ([#1600](https://github.com/kunchenguid/no-mistakes/issues/1600)) ([d953176](https://github.com/kunchenguid/no-mistakes/commit/d953176e9ff31b6b295a94ec7940742d2fa26070))
* **db:** order filesystem-identity repo lookup by insertion, strengthen case-identity test ([#1479](https://github.com/kunchenguid/no-mistakes/issues/1479)) ([309ed0a](https://github.com/kunchenguid/no-mistakes/commit/309ed0a9fcd117272914ff9d561330040550673a))
* **pipeline:** honor media attachment opt-out with evidence publication ([#1602](https://github.com/kunchenguid/no-mistakes/issues/1602)) ([d48a9af](https://github.com/kunchenguid/no-mistakes/commit/d48a9af4749c287e2fdbf8a76cacd507a6677f49))
* **pipeline:** preserve user-authored findings during review merges ([#1512](https://github.com/kunchenguid/no-mistakes/issues/1512)) ([88ab445](https://github.com/kunchenguid/no-mistakes/commit/88ab445d894a37d0ab08468cd4d863cccba08737))
* **test:** clarify live scenarios as executed product surfaces ([#1603](https://github.com/kunchenguid/no-mistakes/issues/1603)) ([6652db3](https://github.com/kunchenguid/no-mistakes/commit/6652db32250f76b96f1019a1dc936192ef72cfe0))

## [1.100.2](https://github.com/kunchenguid/no-mistakes/compare/v1.100.1...v1.100.2) (2026-10-24)


### Bug Fixes

* **agent:** report evidence on blank Claude exit and keep finished results ([#1566](https://github.com/kunchenguid/no-mistakes/issues/1566)) ([764432a](https://github.com/kunchenguid/no-mistakes/commit/764432a3a1f688e093bee86c519e052b426ed3df))
* **daemon:** scope Windows logon task trigger to the installing user ([#1578](https://github.com/kunchenguid/no-mistakes/issues/1578)) ([9b0da79](https://github.com/kunchenguid/no-mistakes/commit/9b0da79e98475642b63fdc81e698e826e8fd2659))
* **pipeline:** fit fix-agent commit summaries to the subject budget ([#1574](https://github.com/kunchenguid/no-mistakes/issues/1574)) ([69143e7](https://github.com/kunchenguid/no-mistakes/commit/69143e74d877e284321d5edcd224f02dc57a4f90))

## [1.100.1](https://github.com/kunchenguid/no-mistakes/compare/v1.100.0...v1.100.1) (2026-10-23)


### Bug Fixes

* **pipeline:** apply commit settings to a fix agent's own commits ([#1472](https://github.com/kunchenguid/no-mistakes/issues/1472)) ([fb278c2](https://github.com/kunchenguid/no-mistakes/commit/fb278c27db66bbabc5db3e308e6a9c33a4bbb66f))
* **shellenv:** accept a clean childless Windows exit in the child-completion check ([#1541](https://github.com/kunchenguid/no-mistakes/issues/1541)) ([cc062e8](https://github.com/kunchenguid/no-mistakes/commit/cc062e897cd2db842b238aacc640d0731daeb6d5))

## [1.100.0](https://github.com/kunchenguid/no-mistakes/compare/v1.99.1...v1.100.0) (2026-10-21)


### Features

* **cli:** expose the gate-level abort through axi respond ([#1478](https://github.com/kunchenguid/no-mistakes/issues/1478)) ([1cb1e7d](https://github.com/kunchenguid/no-mistakes/commit/1cb1e7dfa067babbf3afbbe054da38863e615eb7))
* **config:** add trusted repository-level review.agent_timeout ([#1540](https://github.com/kunchenguid/no-mistakes/issues/1540)) ([aeba928](https://github.com/kunchenguid/no-mistakes/commit/aeba928caba574a7bef2dd311699936b0b3ef71b))


### Bug Fixes

* **pipeline:** keep fixer edits when a verification tool is missing ([#1539](https://github.com/kunchenguid/no-mistakes/issues/1539)) ([ea987ab](https://github.com/kunchenguid/no-mistakes/commit/ea987abe5922c10309efbc9111b559f2143c2779))
* **scm/gitea:** match CI runs to the PR by number or source branch ([#1537](https://github.com/kunchenguid/no-mistakes/issues/1537)) ([7703126](https://github.com/kunchenguid/no-mistakes/commit/77031262be56388250b2b51b67bef24811204c1e))

## [1.99.1](https://github.com/kunchenguid/no-mistakes/compare/v1.99.0...v1.99.1) (2026-10-20)


### Bug Fixes

* **pipeline:** repair merge conflicts against newer base commits ([#1547](https://github.com/kunchenguid/no-mistakes/issues/1547)) ([97f800e](https://github.com/kunchenguid/no-mistakes/commit/97f800ef40b60ff6a7efc35ca36d87cf862be312))
* **pr:** resolve the GitHub token once per PR media render ([#1545](https://github.com/kunchenguid/no-mistakes/issues/1545)) ([1689ea2](https://github.com/kunchenguid/no-mistakes/commit/1689ea2558072e0d21a23fd9a0aebd6daefc3e8f))
* **scm/gitlab:** treat a blocking manual job as a wait, not a skip ([#1526](https://github.com/kunchenguid/no-mistakes/issues/1526)) ([bd48db5](https://github.com/kunchenguid/no-mistakes/commit/bd48db525f62911935daf57e70277278bbccdac2))

## [1.99.0](https://github.com/kunchenguid/no-mistakes/compare/v1.98.0...v1.99.0) (2026-10-18)


### Features

* add opt-in quota-aware agent routing ([#1530](https://github.com/kunchenguid/no-mistakes/issues/1530)) ([3991662](https://github.com/kunchenguid/no-mistakes/commit/3991662a3eb0bb00eeca0980f9723b4ff0a5ad16))
* **agent:** add OpenCode v2 session-based adapter ([#1521](https://github.com/kunchenguid/no-mistakes/issues/1521)) ([d228adb](https://github.com/kunchenguid/no-mistakes/commit/d228adbdddb1ddbb9e5bdc45423b646716b0b1ad))
* **pipeline:** add opt-in retries for crashed agent steps ([#1520](https://github.com/kunchenguid/no-mistakes/issues/1520)) ([5872783](https://github.com/kunchenguid/no-mistakes/commit/58727831845fb73d15dd36d6389a6397b72009b5))
* **pipeline:** make finishing runs at checks-passed opt-in ([#1387](https://github.com/kunchenguid/no-mistakes/issues/1387)) ([42d7c79](https://github.com/kunchenguid/no-mistakes/commit/42d7c79d6e70840e93717c0f3582df3580922f34))


### Bug Fixes

* **scm/gitlab:** read the head pipeline's aggregate, trigger jobs, and external status checks ([#1525](https://github.com/kunchenguid/no-mistakes/issues/1525)) ([c7692c1](https://github.com/kunchenguid/no-mistakes/commit/c7692c1cb3a4ab58255c889b21c8e4a46e3a4913))

## [1.98.0](https://github.com/kunchenguid/no-mistakes/compare/v1.97.2...v1.98.0) (2026-10-17)


### Features

* **daemon:** add checkpoint retry for failed runs ([#1496](https://github.com/kunchenguid/no-mistakes/issues/1496)) ([59340fb](https://github.com/kunchenguid/no-mistakes/commit/59340fbae30bb34a05d8d2c68074f4f39563369a))
* **pipeline:** continue incomplete Review coverage in the same run ([#1490](https://github.com/kunchenguid/no-mistakes/issues/1490)) ([fd8d6fa](https://github.com/kunchenguid/no-mistakes/commit/fd8d6fa8a1a423797405e18973298710ef648f59))
* **pipeline:** record gate response origins ([#1514](https://github.com/kunchenguid/no-mistakes/issues/1514)) ([d39cd9e](https://github.com/kunchenguid/no-mistakes/commit/d39cd9e5e30d10effc511c86786dd9e30df35dbd))


### Bug Fixes

* **agent:** retry transient Pi invocation failures ([#1516](https://github.com/kunchenguid/no-mistakes/issues/1516)) ([b5f1c65](https://github.com/kunchenguid/no-mistakes/commit/b5f1c65f776ef2818b060b68d12a71bad6f85061))
* **update:** restart the daemon through the newly installed binary ([#1493](https://github.com/kunchenguid/no-mistakes/issues/1493)) ([e3ce34e](https://github.com/kunchenguid/no-mistakes/commit/e3ce34e8c749e2fc2850b402a1069fcd55c90580)), closes [#1383](https://github.com/kunchenguid/no-mistakes/issues/1383)

## [1.97.2](https://github.com/kunchenguid/no-mistakes/compare/v1.97.1...v1.97.2) (2026-10-15)


### Bug Fixes

* **pipeline:** restore every caret pair in legacy appendix digest fallback ([#1473](https://github.com/kunchenguid/no-mistakes/issues/1473)) ([1773fc4](https://github.com/kunchenguid/no-mistakes/commit/1773fc4b465bd154ed225c909eec271ab8fc73d2))
* **scm:** update GitHub PR content over REST instead of gh pr edit ([#1477](https://github.com/kunchenguid/no-mistakes/issues/1477)) ([9c0a7e2](https://github.com/kunchenguid/no-mistakes/commit/9c0a7e2c85ff2f6c0a87c120207c5cc9d304e365))

## [1.97.1](https://github.com/kunchenguid/no-mistakes/compare/v1.97.0...v1.97.1) (2026-10-14)


### Bug Fixes

* **agent:** keep Claude's structured submission through a prose-only result ([#1458](https://github.com/kunchenguid/no-mistakes/issues/1458)) ([5c43190](https://github.com/kunchenguid/no-mistakes/commit/5c43190fdc659fa1e56354207cd8e6dcc2a78e1f))
* **agent:** skip a retry that cannot finish inside the step deadline ([#1464](https://github.com/kunchenguid/no-mistakes/issues/1464)) ([d89a268](https://github.com/kunchenguid/no-mistakes/commit/d89a268252717da3b05691f30d68d11aaaf6f8c1))
* **cli:** allow daemon lifecycle commands with an older daemon ([#1462](https://github.com/kunchenguid/no-mistakes/issues/1462)) ([108c881](https://github.com/kunchenguid/no-mistakes/commit/108c88116f5d975782ec6caed756c8f6cb114bdd))

## [1.97.0](https://github.com/kunchenguid/no-mistakes/compare/v1.96.0...v1.97.0) (2026-10-14)


### Features

* **config:** customize push and evidence commit messages ([#1448](https://github.com/kunchenguid/no-mistakes/issues/1448)) ([5f3dcd1](https://github.com/kunchenguid/no-mistakes/commit/5f3dcd118496dd7375b1625652bf61c336fa6592))


### Bug Fixes

* **daemon:** accept a case-variant spelling of the gate path ([#1455](https://github.com/kunchenguid/no-mistakes/issues/1455)) ([542881b](https://github.com/kunchenguid/no-mistakes/commit/542881b087da9878c78033ce2c2ce8e6e0f5e55d)), closes [#1452](https://github.com/kunchenguid/no-mistakes/issues/1452)
* **pipeline:** bound prompts and enforce Test completion ([#1449](https://github.com/kunchenguid/no-mistakes/issues/1449)) ([1afdd47](https://github.com/kunchenguid/no-mistakes/commit/1afdd473303f3f7ad114dfb4ce2131c54db19e75))

## [1.96.0](https://github.com/kunchenguid/no-mistakes/compare/v1.95.0...v1.96.0) (2026-10-13)


### Features

* **ci:** opt-in carry of Review approval across a pure-replay rebase repair ([#1442](https://github.com/kunchenguid/no-mistakes/issues/1442)) ([911ab15](https://github.com/kunchenguid/no-mistakes/commit/911ab1506cda7b0ab9acdd5c8a7d42165a5f4be2))


### Bug Fixes

* **daemon:** guard daemon start's drift restart against active runs ([#1443](https://github.com/kunchenguid/no-mistakes/issues/1443)) ([54c1550](https://github.com/kunchenguid/no-mistakes/commit/54c155053a7fad1e5fac3b5b04c186e7ed93c39c)), closes [#1425](https://github.com/kunchenguid/no-mistakes/issues/1425)
* **daemon:** keep runs parked at an approval gate across a clean stop ([#1438](https://github.com/kunchenguid/no-mistakes/issues/1438)) ([82747bc](https://github.com/kunchenguid/no-mistakes/commit/82747bcd7f5cf3e558c7d449ac9eb240e7934aca))
* **gitlab:** ignore allowed job failures ([#1439](https://github.com/kunchenguid/no-mistakes/issues/1439)) ([3cb4df4](https://github.com/kunchenguid/no-mistakes/commit/3cb4df456cd092464a154e24f417397fdff67d47))

## [1.95.0](https://github.com/kunchenguid/no-mistakes/compare/v1.94.0...v1.95.0) (2026-10-12)


### Features

* **config:** allow machine-local PR publication defaults ([#1430](https://github.com/kunchenguid/no-mistakes/issues/1430)) ([c80bff0](https://github.com/kunchenguid/no-mistakes/commit/c80bff06ac6aa4c040970b629d39f84e9509ea6f))


### Bug Fixes

* **pipeline:** let a no-op document pass succeed with an empty summary ([#1431](https://github.com/kunchenguid/no-mistakes/issues/1431)) ([3f2d556](https://github.com/kunchenguid/no-mistakes/commit/3f2d556da73fb684828a0a5c6e3fb29ff8e746e7))
* **pipeline:** opt-in rebase of a green GitHub PR that is BEHIND its base ([#1404](https://github.com/kunchenguid/no-mistakes/issues/1404)) ([e20dec9](https://github.com/kunchenguid/no-mistakes/commit/e20dec9820d821bc38f62f4f7bd52f58f3ea760a))
* **scm:** support tea 1.0 alongside tea 0.x in the Gitea adapter ([#1437](https://github.com/kunchenguid/no-mistakes/issues/1437)) ([0afa72c](https://github.com/kunchenguid/no-mistakes/commit/0afa72cb5164896e9c42fddd446161abd337db7d))

## [1.94.0](https://github.com/kunchenguid/no-mistakes/compare/v1.93.0...v1.94.0) (2026-10-11)


### Features

* **scm:** add Cursor Origin SCM provider ([#1242](https://github.com/kunchenguid/no-mistakes/issues/1242)) ([9818eec](https://github.com/kunchenguid/no-mistakes/commit/9818eec7d2544265f50cc14cdd9866da97d599df))


### Bug Fixes

* **branchsync:** return custody at an unverified head that extends the gate branch ([#1423](https://github.com/kunchenguid/no-mistakes/issues/1423)) ([21c3920](https://github.com/kunchenguid/no-mistakes/commit/21c39201305a3f8a8ccc8b9844ac6a1f8c7c77a9))
* **evidence:** redact home-directory paths in published text evidence ([#1417](https://github.com/kunchenguid/no-mistakes/issues/1417)) ([ea0be91](https://github.com/kunchenguid/no-mistakes/commit/ea0be911b81077781475974b6bca3c9dbeb17c4e))
* **pipeline:** give each GitHub evidence attachment its own paragraph ([#1418](https://github.com/kunchenguid/no-mistakes/issues/1418)) ([3913d32](https://github.com/kunchenguid/no-mistakes/commit/3913d32756273c1272882a9baf6a5a381045bfbd))

## [1.93.0](https://github.com/kunchenguid/no-mistakes/compare/v1.92.0...v1.93.0) (2026-10-10)


### Features

* **pipeline:** log the two silent attestation skips before push ([#1400](https://github.com/kunchenguid/no-mistakes/issues/1400)) ([e5ce16b](https://github.com/kunchenguid/no-mistakes/commit/e5ce16b2cbc63b6fedd1a600043d2bd8ebdaa851))


### Bug Fixes

* **gate:** let rebased-equivalent mirror commits reconcile when later live commits edited them ([#1238](https://github.com/kunchenguid/no-mistakes/issues/1238)) ([f5b4bf9](https://github.com/kunchenguid/no-mistakes/commit/f5b4bf92df755e5526d18cfeeb321a6446ebadb1))
* **pipeline:** preserve unselected Test findings during auto-fix ([#1407](https://github.com/kunchenguid/no-mistakes/issues/1407)) ([40a56a7](https://github.com/kunchenguid/no-mistakes/commit/40a56a7f27f33115c1b12774db77f7b93be1a10a))
* **scm:** bind GitLab CI evidence to the delivered commit ([#1401](https://github.com/kunchenguid/no-mistakes/issues/1401)) ([ec80c6a](https://github.com/kunchenguid/no-mistakes/commit/ec80c6a83fbf672f3245b52d76626644ac098c31))
* **scm:** reject unreadable GitLab check responses ([#1370](https://github.com/kunchenguid/no-mistakes/issues/1370)) ([8920066](https://github.com/kunchenguid/no-mistakes/commit/8920066df6c108d16df1ea98747772bbe2175712))

## [1.92.0](https://github.com/kunchenguid/no-mistakes/compare/v1.91.0...v1.92.0) (2026-10-09)


### Features

* **pipeline:** add bounded auto-fix rounds for command gates ([#1379](https://github.com/kunchenguid/no-mistakes/issues/1379)) ([fd2179f](https://github.com/kunchenguid/no-mistakes/commit/fd2179fd0b0058ac75b6546bcde998d6f6d114c8))
* **pipeline:** support GitLab review-bot findings and issue closure ([#1386](https://github.com/kunchenguid/no-mistakes/issues/1386)) ([eaae260](https://github.com/kunchenguid/no-mistakes/commit/eaae260b45392a0df9457b40af7ed07b4c0aad68))
* **pipeline:** support structured command gate findings ([#1381](https://github.com/kunchenguid/no-mistakes/issues/1381)) ([ebbfdd0](https://github.com/kunchenguid/no-mistakes/commit/ebbfdd027dacd71257beb782b383d3a41e12a7e1))
* **scm:** accept a Forgejo SSH domain that differs from the web host ([#1140](https://github.com/kunchenguid/no-mistakes/issues/1140)) ([aaac026](https://github.com/kunchenguid/no-mistakes/commit/aaac02668c215204c2907d674e41f07275e2bbeb))


### Bug Fixes

* **agent:** retry claude runs that end on a transient API error ([#1376](https://github.com/kunchenguid/no-mistakes/issues/1376)) ([afd12eb](https://github.com/kunchenguid/no-mistakes/commit/afd12eb086673480ff383c2c77f7bcff178bf56c))
* **branchsync:** name a safe checkout as the blocked_diverged next action ([#1396](https://github.com/kunchenguid/no-mistakes/issues/1396)) ([2e00ba8](https://github.com/kunchenguid/no-mistakes/commit/2e00ba80c2b81af34fc9b73243ee1102f6ca08a4))
* **daemon:** honor trusted project agent for Pi run profiles ([#1389](https://github.com/kunchenguid/no-mistakes/issues/1389)) ([6c00cd8](https://github.com/kunchenguid/no-mistakes/commit/6c00cd82a3e9aa5822ef7d201f073176c09e29ad))
* **pipeline:** use latest review round's risk assessment on carry-forward ([#1377](https://github.com/kunchenguid/no-mistakes/issues/1377)) ([05f69ab](https://github.com/kunchenguid/no-mistakes/commit/05f69ab061d5b971ac4a143c7eee3a350a885a9f))
* **scm:** read gh pr list, create and checks from stdout only ([#1375](https://github.com/kunchenguid/no-mistakes/issues/1375)) ([e1c3809](https://github.com/kunchenguid/no-mistakes/commit/e1c38098122d417dd675b1b062113be25a9a2088))

## [1.91.0](https://github.com/kunchenguid/no-mistakes/compare/v1.90.0...v1.91.0) (2026-10-08)


### Features

* **cli:** accept --run on axi respond ([#1359](https://github.com/kunchenguid/no-mistakes/issues/1359)) ([80535af](https://github.com/kunchenguid/no-mistakes/commit/80535af11994195ebbe679a7661d684f60700b84))
* **pipeline:** opt-in ci.review_bot_comments to read green review-bot comments ([#1356](https://github.com/kunchenguid/no-mistakes/issues/1356)) ([a888b78](https://github.com/kunchenguid/no-mistakes/commit/a888b78f0420fbf008ef299fd219f41dc13c422f))


### Bug Fixes

* **daemon:** treat a refused socket with a gone daemon as not running ([#1369](https://github.com/kunchenguid/no-mistakes/issues/1369)) ([baa5dff](https://github.com/kunchenguid/no-mistakes/commit/baa5dff3a869ce76d1ceabb698581a9ebe1b6358))
* **pipeline:** separate details blocks from adjacent PR summary lines ([#1362](https://github.com/kunchenguid/no-mistakes/issues/1362)) ([1756949](https://github.com/kunchenguid/no-mistakes/commit/1756949eda07be706898da512725c65c080d5616))

## [1.90.0](https://github.com/kunchenguid/no-mistakes/compare/v1.89.0...v1.90.0) (2026-10-07)


### Features

* **daemon:** add macOS daemon uninstall ([#1355](https://github.com/kunchenguid/no-mistakes/issues/1355)) ([32e4de0](https://github.com/kunchenguid/no-mistakes/commit/32e4de0b3e07f794fe11707d01e4c67e236213f0))


### Bug Fixes

* **axi:** require explicit declines and preserve earlier fix decisions ([#1351](https://github.com/kunchenguid/no-mistakes/issues/1351)) ([fa8c12c](https://github.com/kunchenguid/no-mistakes/commit/fa8c12cf3f525b4715906e52d570d4c07df0ec53))
* **ipc:** refuse an over-long daemon socket path with a clear message ([#1354](https://github.com/kunchenguid/no-mistakes/issues/1354)) ([ca7cee9](https://github.com/kunchenguid/no-mistakes/commit/ca7cee915b7744ac445fbaa7b819561a62f6f4fb))

## [1.89.0](https://github.com/kunchenguid/no-mistakes/compare/v1.88.0...v1.89.0) (2026-10-06)


### Features

* **config:** operator-owned review and document instructions ([#1296](https://github.com/kunchenguid/no-mistakes/issues/1296)) ([05d0ce8](https://github.com/kunchenguid/no-mistakes/commit/05d0ce8e8fb022d16230479d63e098261e985449))
* **scm:** add provider plugins for external PR and CI hosts ([#1319](https://github.com/kunchenguid/no-mistakes/issues/1319)) ([f19aece](https://github.com/kunchenguid/no-mistakes/commit/f19aecea0d0b6341dcb91ffd8e9e98e3dfd2e9dc))


### Bug Fixes

* **agent:** enforce Pi structured output with a strict schema tool ([#1290](https://github.com/kunchenguid/no-mistakes/issues/1290)) ([130bcff](https://github.com/kunchenguid/no-mistakes/commit/130bcff59e5d6362989edf8f7768d2ef49beb85b))
* **eval:** include cache tokens in replay cost reporting ([#1335](https://github.com/kunchenguid/no-mistakes/issues/1335)) ([2232578](https://github.com/kunchenguid/no-mistakes/commit/2232578802081c0b07d42c970866e7b1eac25514))

## [1.88.0](https://github.com/kunchenguid/no-mistakes/compare/v1.87.1...v1.88.0) (2026-10-05)


### Features

* add Nix flake packaging and refuse self-update in the Nix store ([#1324](https://github.com/kunchenguid/no-mistakes/issues/1324)) ([4cf8134](https://github.com/kunchenguid/no-mistakes/commit/4cf8134b853b218af70c7f4d60a9a5e7c1822d84))
* **config:** add commit.trailers naming the agent and model behind fix commits ([#1329](https://github.com/kunchenguid/no-mistakes/issues/1329)) ([18f3fe3](https://github.com/kunchenguid/no-mistakes/commit/18f3fe3a1a0b13ee951088ec18e9dd5ddcf03de2))
* **testguidance:** require independent test oracles ([#1305](https://github.com/kunchenguid/no-mistakes/issues/1305)) ([1495bd4](https://github.com/kunchenguid/no-mistakes/commit/1495bd43d59ed9f6bf9662d599fd0dacb621d780))


### Bug Fixes

* **pipeline:** render skipped steps as skipped ([#1315](https://github.com/kunchenguid/no-mistakes/issues/1315)) ([3bbdc42](https://github.com/kunchenguid/no-mistakes/commit/3bbdc420119f323b19666d359bbb79a7211a0e75))
* **steps:** pin preparation snapshot diff format ([#1314](https://github.com/kunchenguid/no-mistakes/issues/1314)) ([e5a08d4](https://github.com/kunchenguid/no-mistakes/commit/e5a08d4ff6f1f219bd9cba6a7e3c6d0e7271ae46)), closes [#1311](https://github.com/kunchenguid/no-mistakes/issues/1311)

## [1.87.1](https://github.com/kunchenguid/no-mistakes/compare/v1.87.0...v1.87.1) (2026-10-04)


### Bug Fixes

* **scm:** canonicalize GitHub and GitLab SSH-over-HTTPS endpoints after ssh -G ([#1307](https://github.com/kunchenguid/no-mistakes/issues/1307)) ([78d2668](https://github.com/kunchenguid/no-mistakes/commit/78d2668783b2e1736402e4207589a7cfc4e14a48)), closes [#561](https://github.com/kunchenguid/no-mistakes/issues/561)

## [1.87.0](https://github.com/kunchenguid/no-mistakes/compare/v1.86.1...v1.87.0) (2026-10-03)


### Features

* **pipeline:** add opt-in still-working caps for agent timeouts ([#1128](https://github.com/kunchenguid/no-mistakes/issues/1128)) ([08f6c3d](https://github.com/kunchenguid/no-mistakes/commit/08f6c3d60e64c41106d545d8f552b9174c50d26a))
* **pipeline:** add structured --closes issue references for generated PRs ([#1288](https://github.com/kunchenguid/no-mistakes/issues/1288)) ([4c9f642](https://github.com/kunchenguid/no-mistakes/commit/4c9f6423c8e7570fe8a3d5516c78391654591d95))


### Bug Fixes

* **daemon:** reap leftover run worktrees and never-cleaned run logs ([#1188](https://github.com/kunchenguid/no-mistakes/issues/1188)) ([449215e](https://github.com/kunchenguid/no-mistakes/commit/449215e26838bb85108178578618f128b70158ba))

## [1.86.1](https://github.com/kunchenguid/no-mistakes/compare/v1.86.0...v1.86.1) (2026-10-02)


### Bug Fixes

* **pipeline:** attribute review schema-retry exhaustion across distinct fields ([#1283](https://github.com/kunchenguid/no-mistakes/issues/1283)) ([728ffe0](https://github.com/kunchenguid/no-mistakes/commit/728ffe0f226527a77358bb265be6073c0786367e))
* **pipeline:** declare machine-local command overrides once per step ([#1276](https://github.com/kunchenguid/no-mistakes/issues/1276)) ([d402d5f](https://github.com/kunchenguid/no-mistakes/commit/d402d5f62de686d24eca3146f37a0792e85f8c85))
* **pipeline:** keep submodules that commands.prepare checks out ([#1279](https://github.com/kunchenguid/no-mistakes/issues/1279)) ([6675304](https://github.com/kunchenguid/no-mistakes/commit/667530452f6eede6989beeff224954594942d35e))

## [1.86.0](https://github.com/kunchenguid/no-mistakes/compare/v1.85.3...v1.86.0) (2026-10-01)


### Features

* **cli:** accept run intent from files or stdin ([#1273](https://github.com/kunchenguid/no-mistakes/issues/1273)) ([71cb1ea](https://github.com/kunchenguid/no-mistakes/commit/71cb1ea0d5c0b3372567389e5d615528e2009dd6))
* **config:** add machine-local additional checks and nice priority to repository_overrides ([#1270](https://github.com/kunchenguid/no-mistakes/issues/1270)) ([f4b85ae](https://github.com/kunchenguid/no-mistakes/commit/f4b85ae161cef8f14e289cc90aebae044ed570b9))
* **pipeline:** attribute failing Test command output to the change or the base ([#1274](https://github.com/kunchenguid/no-mistakes/issues/1274)) ([44e3370](https://github.com/kunchenguid/no-mistakes/commit/44e337034dec1d822fcd32cbde7cc8699045c525))


### Bug Fixes

* **cli:** follow the run after the answer that resumes the reviewer ([#1261](https://github.com/kunchenguid/no-mistakes/issues/1261)) ([cf93ddc](https://github.com/kunchenguid/no-mistakes/commit/cf93ddc28b79ecff5500d07a9d57e0ff0276e7c8))
* **pipeline:** scope branch changes against the effective PR base ([#1267](https://github.com/kunchenguid/no-mistakes/issues/1267)) ([e043200](https://github.com/kunchenguid/no-mistakes/commit/e0432007c17c3a64e49bb5d6d8a325a573882660))

## [1.85.3](https://github.com/kunchenguid/no-mistakes/compare/v1.85.2...v1.85.3) (2026-09-29)


### Bug Fixes

* **gate:** credit recovery anchors when reconciling private mirror branches ([#1236](https://github.com/kunchenguid/no-mistakes/issues/1236)) ([bff2d06](https://github.com/kunchenguid/no-mistakes/commit/bff2d06f8019720dceb8529fef1f04acf3af4d44))

## [1.85.2](https://github.com/kunchenguid/no-mistakes/compare/v1.85.1...v1.85.2) (2026-09-29)


### Bug Fixes

* **cli:** show axi finding descriptions verbatim and keep them readable after a gate resolves ([#1219](https://github.com/kunchenguid/no-mistakes/issues/1219)) ([3a5fd7e](https://github.com/kunchenguid/no-mistakes/commit/3a5fd7ed4eaaaa9f66633ac4228a0e58e5f30b18))

## [1.85.1](https://github.com/kunchenguid/no-mistakes/compare/v1.85.0...v1.85.1) (2026-09-28)


### Bug Fixes

* **branchsync:** recover from rewritten remote push bindings ([#1195](https://github.com/kunchenguid/no-mistakes/issues/1195)) ([10de791](https://github.com/kunchenguid/no-mistakes/commit/10de791c738136d428f88c8d92465e56efe38c33))
* **pipeline:** complete review coverage in one focused pass ([#1232](https://github.com/kunchenguid/no-mistakes/issues/1232)) ([ac8e342](https://github.com/kunchenguid/no-mistakes/commit/ac8e342c54b97a99936dddc238198db342b7b966))

## [1.85.0](https://github.com/kunchenguid/no-mistakes/compare/v1.84.0...v1.85.0) (2026-09-27)


### Features

* **pipeline:** add configurable PR appendix modes ([#1228](https://github.com/kunchenguid/no-mistakes/issues/1228)) ([8635e4b](https://github.com/kunchenguid/no-mistakes/commit/8635e4b36e7bd0a1de2b9206ec741d485f7673ab))

## [1.84.0](https://github.com/kunchenguid/no-mistakes/compare/v1.83.2...v1.84.0) (2026-09-26)


### Features

* **cli:** attach verification plans to new runs ([#1186](https://github.com/kunchenguid/no-mistakes/issues/1186)) ([f95ff57](https://github.com/kunchenguid/no-mistakes/commit/f95ff57a29c1ede8cbde54b7456b5a603a5eb37a))
* **pipeline:** let the reviewer ask questions behind review.conversation ([#1104](https://github.com/kunchenguid/no-mistakes/issues/1104)) ([0e46580](https://github.com/kunchenguid/no-mistakes/commit/0e46580f4202547903d0c6e2470c11063818dfa1))
* **pipeline:** prepare dependencies for agent-only tests ([#1216](https://github.com/kunchenguid/no-mistakes/issues/1216)) ([28b4833](https://github.com/kunchenguid/no-mistakes/commit/28b48335efc1b92ae4bf355248594c8761e25eb8))


### Bug Fixes

* **pipeline:** preserve human decisions in later step prompts ([#1224](https://github.com/kunchenguid/no-mistakes/issues/1224)) ([178e678](https://github.com/kunchenguid/no-mistakes/commit/178e67844cdb407dd0457099f71f48eb4d943049))
* **pipeline:** prevent recorded-decision revalidation loops ([#1206](https://github.com/kunchenguid/no-mistakes/issues/1206)) ([677b2f5](https://github.com/kunchenguid/no-mistakes/commit/677b2f5177479647ddfb94a367ac2ba4e125009c))
* **pipeline:** remove decision revalidation and unblock file-less review findings ([#1221](https://github.com/kunchenguid/no-mistakes/issues/1221)) ([7e00a9d](https://github.com/kunchenguid/no-mistakes/commit/7e00a9d200c5300317ea40120812bb031d5a8bb1))
* **shellenv:** fail only the step that runs out of memory, not the daemon ([#1199](https://github.com/kunchenguid/no-mistakes/issues/1199)) ([1740b30](https://github.com/kunchenguid/no-mistakes/commit/1740b30ab3a7fab0f3297a11000adca1deeb8b90))

## [1.83.2](https://github.com/kunchenguid/no-mistakes/compare/v1.83.1...v1.83.2) (2026-09-25)


### Bug Fixes

* **pipeline:** reconcile mirrors from a run's last published head ([#1193](https://github.com/kunchenguid/no-mistakes/issues/1193)) ([fd89fe8](https://github.com/kunchenguid/no-mistakes/commit/fd89fe842a6bdc4bf731e8f20599436581b274e6))
* **pipeline:** require workarounds before marking Test scenarios untested ([#1201](https://github.com/kunchenguid/no-mistakes/issues/1201)) ([e15cfad](https://github.com/kunchenguid/no-mistakes/commit/e15cfad17e91fbdcc2864ac641f568598eacb336))
* **pipeline:** review memory-file changes without blocking them ([#1203](https://github.com/kunchenguid/no-mistakes/issues/1203)) ([844ac2f](https://github.com/kunchenguid/no-mistakes/commit/844ac2fe2d2115f66ab9617e0ab191a837b4280a))

## [1.83.1](https://github.com/kunchenguid/no-mistakes/compare/v1.83.0...v1.83.1) (2026-09-24)


### Bug Fixes

* **paths:** resolve gate hook helpers' NM_HOME from the gate, not the environment ([#1187](https://github.com/kunchenguid/no-mistakes/issues/1187)) ([416215c](https://github.com/kunchenguid/no-mistakes/commit/416215ce03ef5bd93b3e685d79ff76a8dacb0a9c))
* **pipeline:** keep agent memory files out of automated edits ([#1189](https://github.com/kunchenguid/no-mistakes/issues/1189)) ([a2ba538](https://github.com/kunchenguid/no-mistakes/commit/a2ba538bfd28b597b47aad0a309726e095d55722))

## [1.83.0](https://github.com/kunchenguid/no-mistakes/compare/v1.82.0...v1.83.0) (2026-09-24)


### Features

* **config:** per-repository machine-local commit and title overrides ([#1179](https://github.com/kunchenguid/no-mistakes/issues/1179)) ([15a6204](https://github.com/kunchenguid/no-mistakes/commit/15a62047b61d6dee0532823a79b987f29671ce5f))


### Bug Fixes

* **gate:** detect fork-as-origin layout and refuse with --fork-url guidance ([#1183](https://github.com/kunchenguid/no-mistakes/issues/1183)) ([a7ab68b](https://github.com/kunchenguid/no-mistakes/commit/a7ab68b144de59baf11595b8a463370072aaf62a))
* **pipeline:** resolve branch base against freshly fetched base-branch tip ([#1147](https://github.com/kunchenguid/no-mistakes/issues/1147)) ([de50789](https://github.com/kunchenguid/no-mistakes/commit/de5078977e24f8752d88b8527221d8e15a1b9bcf))
* **scm:** read jobless action_required workflow runs as awaiting maintainer approval ([#1185](https://github.com/kunchenguid/no-mistakes/issues/1185)) ([95c1ec7](https://github.com/kunchenguid/no-mistakes/commit/95c1ec78a8df491283196ae7dd6c648e7a3b521f)), closes [#1182](https://github.com/kunchenguid/no-mistakes/issues/1182)

## [1.82.0](https://github.com/kunchenguid/no-mistakes/compare/v1.81.0...v1.82.0) (2026-09-23)


### Features

* **agent:** support Devin CLI as an ACP alias ([#1168](https://github.com/kunchenguid/no-mistakes/issues/1168)) ([6b4a55b](https://github.com/kunchenguid/no-mistakes/commit/6b4a55b9dc9552589243f8129202b9ec220047f0))


### Bug Fixes

* **daemon:** atomically write NM_HOME capture for detached-start test ([#1172](https://github.com/kunchenguid/no-mistakes/issues/1172)) ([7051487](https://github.com/kunchenguid/no-mistakes/commit/705148782644f1a74ff6f703e40a9a21e1465efa))
* **pipeline:** retire the Jev review pre-brief and its excerpt option ([#1165](https://github.com/kunchenguid/no-mistakes/issues/1165)) ([d66e3b3](https://github.com/kunchenguid/no-mistakes/commit/d66e3b3721b1476f13eea951c866578bd6642bc3))

## [1.81.0](https://github.com/kunchenguid/no-mistakes/compare/v1.80.1...v1.81.0) (2026-09-22)


### Features

* **branchsync:** recover published rebased gate lanes ([#1053](https://github.com/kunchenguid/no-mistakes/issues/1053)) ([718ab85](https://github.com/kunchenguid/no-mistakes/commit/718ab852f253fc3b5539d6629e6b063510ac57f7))
* **pipeline:** add opt-in bounded candidate excerpts to Jev review pre-brief ([#1160](https://github.com/kunchenguid/no-mistakes/issues/1160)) ([11a95ad](https://github.com/kunchenguid/no-mistakes/commit/11a95ad88479fb30a8b79180c971756ff9be6779))
* **review:** opt-in per-round review agent overrides ([#897](https://github.com/kunchenguid/no-mistakes/issues/897)) ([#1141](https://github.com/kunchenguid/no-mistakes/issues/1141)) ([74455c4](https://github.com/kunchenguid/no-mistakes/commit/74455c44ca814c15c2c68b045763060f4b460a27))


### Bug Fixes

* **agent:** trigger prompt-only fallback for unconditional tool_choice rejections ([#1017](https://github.com/kunchenguid/no-mistakes/issues/1017)) ([cd24041](https://github.com/kunchenguid/no-mistakes/commit/cd24041ae58e68a14ae1d7c83e85281cbe0b86bf))
* **ci:** pin require-no-mistakes at v1.80.1 and restore synchronize ([#1145](https://github.com/kunchenguid/no-mistakes/issues/1145)) ([90d1d0f](https://github.com/kunchenguid/no-mistakes/commit/90d1d0ffa05dc3237d70e1bd1e46e139ce24b5f3))

## [1.80.1](https://github.com/kunchenguid/no-mistakes/compare/v1.80.0...v1.80.1) (2026-09-20)


### Bug Fixes

* **pipeline:** preserve recorded human fix decisions ([#1135](https://github.com/kunchenguid/no-mistakes/issues/1135)) ([2c3a301](https://github.com/kunchenguid/no-mistakes/commit/2c3a3013d2a221f4549d7fa7c458a11ef88023e5))

## [1.80.0](https://github.com/kunchenguid/no-mistakes/compare/v1.79.0...v1.80.0) (2026-09-20)


### Features

* **pipeline:** add tighten-only caller-side control to omit the public Intent section ([#1132](https://github.com/kunchenguid/no-mistakes/issues/1132)) ([1d1ef5f](https://github.com/kunchenguid/no-mistakes/commit/1d1ef5f8d8657415ec9dde0342fe3f7f9b574c8c))


### Bug Fixes

* **shellenv:** gracefully cancel Windows repository commands ([#1134](https://github.com/kunchenguid/no-mistakes/issues/1134)) ([14d5e60](https://github.com/kunchenguid/no-mistakes/commit/14d5e60efc9d4d2606d906a56120e3dee7e134e1))

## [1.79.0](https://github.com/kunchenguid/no-mistakes/compare/v1.78.0...v1.79.0) (2026-09-19)


### Features

* **agent:** disable compact-adviser in every pipeline agent subprocess ([#1115](https://github.com/kunchenguid/no-mistakes/issues/1115)) ([4b79b6e](https://github.com/kunchenguid/no-mistakes/commit/4b79b6ef119a8e69d6c46c609dd6959f2efc9c06))
* **pipeline:** add opt-in TypeSafe Jev context pre-brief to review turns ([#1120](https://github.com/kunchenguid/no-mistakes/issues/1120)) ([9b697a7](https://github.com/kunchenguid/no-mistakes/commit/9b697a7bc9448a3d158eb6e8a65c20628535ce08))


### Bug Fixes

* **cli:** bypass pre-push hooks for gate triggers ([#909](https://github.com/kunchenguid/no-mistakes/issues/909)) ([6840d18](https://github.com/kunchenguid/no-mistakes/commit/6840d18689ad84fc570b7603abb80b45a643b06c))
* **pipeline:** close defect classes in review fix rounds ([#1123](https://github.com/kunchenguid/no-mistakes/issues/1123)) ([bfc098c](https://github.com/kunchenguid/no-mistakes/commit/bfc098c6f1d7e37a9db2332129cbe43e64af3937))
* **pipeline:** fail closed on PR attestation refresh ([#910](https://github.com/kunchenguid/no-mistakes/issues/910)) ([b48fa6d](https://github.com/kunchenguid/no-mistakes/commit/b48fa6da49baba46a764ea166371ca4818380436))
* **pipeline:** park Test agent budget cuts for a decision instead of failing the run ([#1114](https://github.com/kunchenguid/no-mistakes/issues/1114)) ([664424f](https://github.com/kunchenguid/no-mistakes/commit/664424f9ee57a1859691f1f9329fd449866c0af2))

## [1.78.0](https://github.com/kunchenguid/no-mistakes/compare/v1.77.1...v1.78.0) (2026-09-17)


### Features

* **daemon:** pin Pi model and reasoning effort per run ([#1072](https://github.com/kunchenguid/no-mistakes/issues/1072)) ([71cd911](https://github.com/kunchenguid/no-mistakes/commit/71cd9110543eeac67fd76180f2bdabd355395ec2))

## [1.77.1](https://github.com/kunchenguid/no-mistakes/compare/v1.77.0...v1.77.1) (2026-09-17)


### Bug Fixes

* **agent:** bound pipeline agent host filesystem searches ([#1096](https://github.com/kunchenguid/no-mistakes/issues/1096)) ([3eb3c25](https://github.com/kunchenguid/no-mistakes/commit/3eb3c25e51a0b19547d56d2b6958c2d521da96df))
* **pipeline:** keep review findings outstanding until verified ([#1095](https://github.com/kunchenguid/no-mistakes/issues/1095)) ([8f683b5](https://github.com/kunchenguid/no-mistakes/commit/8f683b5313fe93b70b4d76f52f37dfd69f187197))
* **pipeline:** report approved Test exceptions as passed-with-override ([#1100](https://github.com/kunchenguid/no-mistakes/issues/1100)) ([2bcb710](https://github.com/kunchenguid/no-mistakes/commit/2bcb710112036952dc794fdebf575ea2626839dc))

## [1.77.0](https://github.com/kunchenguid/no-mistakes/compare/v1.76.0...v1.77.0) (2026-09-16)


### Features

* **pipeline:** integrate a moved base by merging behind rebase.strategy ([#1081](https://github.com/kunchenguid/no-mistakes/issues/1081)) ([ae2e99a](https://github.com/kunchenguid/no-mistakes/commit/ae2e99a8b250eb90e66211ae98508f1b21442293))

## [1.76.0](https://github.com/kunchenguid/no-mistakes/compare/v1.75.3...v1.76.0) (2026-09-15)


### Features

* **config:** add branch capture replacements ([#1077](https://github.com/kunchenguid/no-mistakes/issues/1077)) ([2707071](https://github.com/kunchenguid/no-mistakes/commit/270707132de94f2dcffb9faab54ad1d197538234))

## [1.75.3](https://github.com/kunchenguid/no-mistakes/compare/v1.75.2...v1.75.3) (2026-09-14)


### Bug Fixes

* **deps:** bump golang.org/x/text to v0.41.0 for CVE-2026-56852 ([#1073](https://github.com/kunchenguid/no-mistakes/issues/1073)) ([5173f42](https://github.com/kunchenguid/no-mistakes/commit/5173f42a9ef958f44476f7d7aac1d95815681fc5)), closes [#903](https://github.com/kunchenguid/no-mistakes/issues/903)
* discover existing Azure DevOps PRs without repository webUrl ([#1076](https://github.com/kunchenguid/no-mistakes/issues/1076)) ([0eb367c](https://github.com/kunchenguid/no-mistakes/commit/0eb367ce8ec1b6f9f23bf5a42f5b7a23d8339c31)), closes [#1042](https://github.com/kunchenguid/no-mistakes/issues/1042)

## [1.75.2](https://github.com/kunchenguid/no-mistakes/compare/v1.75.1...v1.75.2) (2026-09-14)


### Bug Fixes

* **pipeline:** attest approved test command failures ([#1070](https://github.com/kunchenguid/no-mistakes/issues/1070)) ([b3b818e](https://github.com/kunchenguid/no-mistakes/commit/b3b818e9e8f040c8257a4fbcd8adcbb0fa568bde))

## [1.75.1](https://github.com/kunchenguid/no-mistakes/compare/v1.75.0...v1.75.1) (2026-09-12)


### Bug Fixes

* **agent:** record honest token usage on failed and cancelled invocations ([#1059](https://github.com/kunchenguid/no-mistakes/issues/1059)) ([fb664f6](https://github.com/kunchenguid/no-mistakes/commit/fb664f6eb58e0b81f34bb570f95a91914fc0c9b2))

## [1.75.0](https://github.com/kunchenguid/no-mistakes/compare/v1.74.0...v1.75.0) (2026-09-12)


### Features

* **config:** add ticket-aware commit and PR titles ([#1020](https://github.com/kunchenguid/no-mistakes/issues/1020)) ([9cf26b0](https://github.com/kunchenguid/no-mistakes/commit/9cf26b0b96cd1f35dc9070c8736e7c803adb21a6))
* **pipeline:** support repository PR templates with author-preserving updates ([#1044](https://github.com/kunchenguid/no-mistakes/issues/1044)) ([36b9e2e](https://github.com/kunchenguid/no-mistakes/commit/36b9e2e98a0fb97aa896fc9555dbffd3c389bddf))


### Bug Fixes

* **agent:** tolerate provider residue and split objects in structured output ([#1050](https://github.com/kunchenguid/no-mistakes/issues/1050)) ([a12b0d5](https://github.com/kunchenguid/no-mistakes/commit/a12b0d5283f9469789f297cb1d6acff53c469a36))
* **pipeline:** handle empty-index repairs and reconcile stale private mirrors ([#1046](https://github.com/kunchenguid/no-mistakes/issues/1046)) ([e94c7a0](https://github.com/kunchenguid/no-mistakes/commit/e94c7a069051a2d4fad1241c341205c42963d937))
* **pipeline:** prevent fake TUI live-validation passes ([#1057](https://github.com/kunchenguid/no-mistakes/issues/1057)) ([bff827f](https://github.com/kunchenguid/no-mistakes/commit/bff827faa6e36d084f081e482e3d0e628d6aca88))
* **pipeline:** rerun a fresh review when the reviewer's output fails schema validation ([#1051](https://github.com/kunchenguid/no-mistakes/issues/1051)) ([1a119a3](https://github.com/kunchenguid/no-mistakes/commit/1a119a3b2747b515dfebbdc2f98a0d5a92edd727))
* **shellenv:** reliably resolve daemon login shell environment ([#1056](https://github.com/kunchenguid/no-mistakes/issues/1056)) ([975ed5b](https://github.com/kunchenguid/no-mistakes/commit/975ed5bfcbdb99f94c73a52f489c5db6ed59c02b))

## [1.74.0](https://github.com/kunchenguid/no-mistakes/compare/v1.73.0...v1.74.0) (2026-09-10)


### Features

* **pipeline:** add repository command gates ([#1030](https://github.com/kunchenguid/no-mistakes/issues/1030)) ([74143ae](https://github.com/kunchenguid/no-mistakes/commit/74143aee1fa6f316491c9d5c105993198c895b8e))


### Bug Fixes

* **branchsync:** recover reviewed equal-tree rewrites ([#1037](https://github.com/kunchenguid/no-mistakes/issues/1037)) ([947c64c](https://github.com/kunchenguid/no-mistakes/commit/947c64c7046d47a924cdfb374887202edf560fc8))

## [1.73.0](https://github.com/kunchenguid/no-mistakes/compare/v1.72.0...v1.73.0) (2026-09-09)


### Features

* **pipeline:** add opt-out for generated PR intent publication ([#1018](https://github.com/kunchenguid/no-mistakes/issues/1018)) ([2696771](https://github.com/kunchenguid/no-mistakes/commit/2696771d8fcb772708164b5e2e381b18b69b321b))


### Bug Fixes

* publish update channels after automated releases ([#1024](https://github.com/kunchenguid/no-mistakes/issues/1024)) ([53ceb81](https://github.com/kunchenguid/no-mistakes/commit/53ceb81ea6920e449684c2d0c275006e7ed99e8c))

## [1.72.0](https://github.com/kunchenguid/no-mistakes/compare/v1.71.0...v1.72.0) (2026-09-08)


### Features

* **agent:** configure independent reviewer and fixer harness profiles ([#1016](https://github.com/kunchenguid/no-mistakes/issues/1016)) ([94afe33](https://github.com/kunchenguid/no-mistakes/commit/94afe335fa0060bccc562cd0512c2c940741d95b))


### Bug Fixes

* **pipeline:** retry invalid test analyzer findings ([#1014](https://github.com/kunchenguid/no-mistakes/issues/1014)) ([42497f8](https://github.com/kunchenguid/no-mistakes/commit/42497f8412214d8f37ed3d0ce807a6ea3692e8e0))

## [1.71.0](https://github.com/kunchenguid/no-mistakes/compare/v1.70.1...v1.71.0) (2026-09-08)


### Features

* **eval:** auto-ingest fixed CI misses ([#1012](https://github.com/kunchenguid/no-mistakes/issues/1012)) ([bace158](https://github.com/kunchenguid/no-mistakes/commit/bace15861522b7613944f68dcf6574d6a202e544))
* **pipeline:** unify CI failures with findings loop ([#1009](https://github.com/kunchenguid/no-mistakes/issues/1009)) ([9a464c2](https://github.com/kunchenguid/no-mistakes/commit/9a464c26fca7962fdd318502358cfa6cb0e1de1c))

## [1.70.1](https://github.com/kunchenguid/no-mistakes/compare/v1.70.0...v1.70.1) (2026-09-07)


### Bug Fixes

* **update:** fetch version metadata from release CDN ([#1007](https://github.com/kunchenguid/no-mistakes/issues/1007)) ([2db4b7f](https://github.com/kunchenguid/no-mistakes/commit/2db4b7f19224bde17018ebfcd38bbe56bd9486f4))

## [1.70.0](https://github.com/kunchenguid/no-mistakes/compare/v1.69.0...v1.70.0) (2026-09-07)


### Features

* **pipeline:** prepare dependencies once per run ([#937](https://github.com/kunchenguid/no-mistakes/issues/937)) ([4603016](https://github.com/kunchenguid/no-mistakes/commit/4603016d04f78f360235704d73b01e2a6eaf6cac))


### Bug Fixes

* **cli:** show elapsed time for the active review round ([#1001](https://github.com/kunchenguid/no-mistakes/issues/1001)) ([2b98e45](https://github.com/kunchenguid/no-mistakes/commit/2b98e458251207404b413ec65cbf205a1cb7ff57))
* **pipeline:** ask before proceeding without a live-testable surface ([#1005](https://github.com/kunchenguid/no-mistakes/issues/1005)) ([8c274f3](https://github.com/kunchenguid/no-mistakes/commit/8c274f37ed2257bb76dea341354a3cc22081ca83))
* **pipeline:** distinguish intended local-main deliveries ([#1003](https://github.com/kunchenguid/no-mistakes/issues/1003)) ([33327b7](https://github.com/kunchenguid/no-mistakes/commit/33327b794639a230c829a0a9ac5398dc22c3e958))

## [1.69.0](https://github.com/kunchenguid/no-mistakes/compare/v1.68.0...v1.69.0) (2026-09-07)


### Features

* **pipeline:** add live validation to the test gate ([#999](https://github.com/kunchenguid/no-mistakes/issues/999)) ([f0a8858](https://github.com/kunchenguid/no-mistakes/commit/f0a8858037a2e798a503cafe3a491e216a25919e))

## [1.68.0](https://github.com/kunchenguid/no-mistakes/compare/v1.67.0...v1.68.0) (2026-09-06)


### Features

* **cli:** add ci-workflow subcommand to generate GitHub Actions CI from repo config ([#984](https://github.com/kunchenguid/no-mistakes/issues/984)) ([9862979](https://github.com/kunchenguid/no-mistakes/commit/9862979aa6f9631ddbcd3518dfa58df2084f0ebe))


### Bug Fixes

* **eval:** compare replay model names only ([#991](https://github.com/kunchenguid/no-mistakes/issues/991)) ([a24f920](https://github.com/kunchenguid/no-mistakes/commit/a24f920b7c322d2996fca65700fafe6d4a563964))
* **pipeline:** attest PR heads before pushing ([#994](https://github.com/kunchenguid/no-mistakes/issues/994)) ([80ab4d8](https://github.com/kunchenguid/no-mistakes/commit/80ab4d88e685d648fac7e1080c925407f2c21f00))
* **pipeline:** isolate review agent timeout budgets ([#962](https://github.com/kunchenguid/no-mistakes/issues/962)) ([8a82308](https://github.com/kunchenguid/no-mistakes/commit/8a82308ded6e3de2e0e574ed3d89424e151b3df4))

## [1.67.0](https://github.com/kunchenguid/no-mistakes/compare/v1.66.0...v1.67.0) (2026-09-06)


### Features

* **daemon:** add atomic nonce-bound launch receipts ([#895](https://github.com/kunchenguid/no-mistakes/issues/895)) ([f093de2](https://github.com/kunchenguid/no-mistakes/commit/f093de2923ce1178812762dba61574a1d6089c8d))


### Bug Fixes

* **cli:** keep AXI attached to slow daemons ([#988](https://github.com/kunchenguid/no-mistakes/issues/988)) ([e9c3b44](https://github.com/kunchenguid/no-mistakes/commit/e9c3b4418e69b0e9d8ec5b38aae57242e165bab0))

## [1.66.0](https://github.com/kunchenguid/no-mistakes/compare/v1.65.4...v1.66.0) (2026-09-05)


### Features

* **pipeline:** add opt-in protected paths for automatic commits ([#970](https://github.com/kunchenguid/no-mistakes/issues/970)) ([bb821d3](https://github.com/kunchenguid/no-mistakes/commit/bb821d3fb9966821834ac25ebb415b81194f20c3))


### Bug Fixes

* **axi:** qualify automatic publication and CI skips ([#975](https://github.com/kunchenguid/no-mistakes/issues/975)) ([5700d0f](https://github.com/kunchenguid/no-mistakes/commit/5700d0f80b17378cf51cb0cbcee275dd00318e79))
* **daemon:** refuse reruns that differ from the clean caller HEAD ([#972](https://github.com/kunchenguid/no-mistakes/issues/972)) ([68ae62f](https://github.com/kunchenguid/no-mistakes/commit/68ae62f18d6d2925fffaa680fec5f2c7ab0cc56d))
* **eval:** normalize provider-qualified model identities ([#982](https://github.com/kunchenguid/no-mistakes/issues/982)) ([9b6d998](https://github.com/kunchenguid/no-mistakes/commit/9b6d99828c8465f9eb387c92c9a44548a3bf4b71))

## [1.65.4](https://github.com/kunchenguid/no-mistakes/compare/v1.65.3...v1.65.4) (2026-09-05)


### Bug Fixes

* **pipeline:** give CI repairs the recorded decision history ([#976](https://github.com/kunchenguid/no-mistakes/issues/976)) ([7808aea](https://github.com/kunchenguid/no-mistakes/commit/7808aeae2702f301b6da4a7cd39935c0adaaf5fe))

## [1.65.3](https://github.com/kunchenguid/no-mistakes/compare/v1.65.2...v1.65.3) (2026-09-04)


### Bug Fixes

* **eval:** preserve agent authentication during replay ([#968](https://github.com/kunchenguid/no-mistakes/issues/968)) ([b99bce8](https://github.com/kunchenguid/no-mistakes/commit/b99bce828e133e2a7682b2bc76a24f3748ff3852))

## [1.65.2](https://github.com/kunchenguid/no-mistakes/compare/v1.65.1...v1.65.2) (2026-09-04)


### Bug Fixes

* **branchsync:** recover custody from bound archives ([#954](https://github.com/kunchenguid/no-mistakes/issues/954)) ([e2f575a](https://github.com/kunchenguid/no-mistakes/commit/e2f575aded870cc92e58b56fd5414ab9b4cb3c2b))
* **pipeline:** fail closed on invalid analyzer output ([#955](https://github.com/kunchenguid/no-mistakes/issues/955)) ([911452b](https://github.com/kunchenguid/no-mistakes/commit/911452b00f942f80238e3c6cc35b8c185146cae8))

## [1.65.1](https://github.com/kunchenguid/no-mistakes/compare/v1.65.0...v1.65.1) (2026-09-04)


### Bug Fixes

* **branchsync:** recover custody when preserved heads are missing ([#958](https://github.com/kunchenguid/no-mistakes/issues/958)) ([100c1f5](https://github.com/kunchenguid/no-mistakes/commit/100c1f55cffa8ded4d6f1b9a7a8a4f4cf4098ea4))

## [1.65.0](https://github.com/kunchenguid/no-mistakes/compare/v1.64.0...v1.65.0) (2026-09-03)


### Features

* **scm:** add draft pull request configuration ([#389](https://github.com/kunchenguid/no-mistakes/issues/389)) ([2c84e5c](https://github.com/kunchenguid/no-mistakes/commit/2c84e5c04ed5776ae902c72cc141fecb95106d17))


### Bug Fixes

* **agent:** nest OpenCode schema format under info ([#949](https://github.com/kunchenguid/no-mistakes/issues/949)) ([b5a2817](https://github.com/kunchenguid/no-mistakes/commit/b5a281758fc2f0a275031cb6be2273b8e67b826f))

## [1.64.0](https://github.com/kunchenguid/no-mistakes/compare/v1.63.0...v1.64.0) (2026-09-03)


### Features

* **pipeline:** add simplification-first review and repair guidance ([#950](https://github.com/kunchenguid/no-mistakes/issues/950)) ([72ffc59](https://github.com/kunchenguid/no-mistakes/commit/72ffc59bf30fc2d2ee85627d1180323bba40aad7))

## [1.63.0](https://github.com/kunchenguid/no-mistakes/compare/v1.62.0...v1.63.0) (2026-09-03)


### Features

* **pipeline:** add authorization and privacy tracing to review ([#946](https://github.com/kunchenguid/no-mistakes/issues/946)) ([961fbfb](https://github.com/kunchenguid/no-mistakes/commit/961fbfb699f968a290351e7977afd78b48f01694))


### Bug Fixes

* **cli:** clarify combined document and lint housekeeping attribution ([#941](https://github.com/kunchenguid/no-mistakes/issues/941)) ([19e5db9](https://github.com/kunchenguid/no-mistakes/commit/19e5db95951f013cd096267a572ce675c05add25))
* **pipeline:** require intended-usage evidence for review findings ([#948](https://github.com/kunchenguid/no-mistakes/issues/948)) ([f9415ab](https://github.com/kunchenguid/no-mistakes/commit/f9415ab1db06a739961e09ed18256e0bd7378806))

## [1.62.0](https://github.com/kunchenguid/no-mistakes/compare/v1.61.0...v1.62.0) (2026-09-02)


### Features

* **axi:** add per-run PR base branch via --base-branch ([#861](https://github.com/kunchenguid/no-mistakes/issues/861)) ([e08143f](https://github.com/kunchenguid/no-mistakes/commit/e08143f8407681d922ad50df9bcf14906095dd57))
* **pipeline:** attach media evidence to GitHub pull requests ([#934](https://github.com/kunchenguid/no-mistakes/issues/934)) ([b262caa](https://github.com/kunchenguid/no-mistakes/commit/b262caa9218d47a4df28e4394cba8c392383d2bb))


### Bug Fixes

* **agent:** take the terminal bare JSON object for ACP agents ([#931](https://github.com/kunchenguid/no-mistakes/issues/931)) ([c6ad6ce](https://github.com/kunchenguid/no-mistakes/commit/c6ad6ce784761c1e7e759147e71f5a9a3b97b13c)), closes [#930](https://github.com/kunchenguid/no-mistakes/issues/930)
* **cli:** make untracked-file guidance safe ([#927](https://github.com/kunchenguid/no-mistakes/issues/927)) ([552c22a](https://github.com/kunchenguid/no-mistakes/commit/552c22adaee2c9d114e47467a03135cfc02ea2c0))
* **pipeline:** never report a CI approval override as a clean pass ([#923](https://github.com/kunchenguid/no-mistakes/issues/923)) ([76fa092](https://github.com/kunchenguid/no-mistakes/commit/76fa0921a9797b09e120c8b5979c4d0e65f88922))

## [1.61.0](https://github.com/kunchenguid/no-mistakes/compare/v1.60.3...v1.61.0) (2026-08-31)


### Features

* **config:** make gate reconcile timings configurable ([#862](https://github.com/kunchenguid/no-mistakes/issues/862)) ([d0c4feb](https://github.com/kunchenguid/no-mistakes/commit/d0c4feb46b2297d548dd284fdf989cd57fa96721))

## [1.60.3](https://github.com/kunchenguid/no-mistakes/compare/v1.60.2...v1.60.3) (2026-08-29)


### Performance Improvements

* **pipeline:** cut CI test latency ([#901](https://github.com/kunchenguid/no-mistakes/issues/901)) ([1a3f74d](https://github.com/kunchenguid/no-mistakes/commit/1a3f74d86d2646967d6f1e7dce8853023c41768c))

## [1.60.2](https://github.com/kunchenguid/no-mistakes/compare/v1.60.1...v1.60.2) (2026-08-29)


### Bug Fixes

* **agent:** pass --print-timeout 24h by default in Antigravity adapter ([#896](https://github.com/kunchenguid/no-mistakes/issues/896)) ([be9138f](https://github.com/kunchenguid/no-mistakes/commit/be9138fdabb528acecafc78005b277028e1612c9))
* **pipeline:** harden CI repair scope and attestation ([#899](https://github.com/kunchenguid/no-mistakes/issues/899)) ([4a84a15](https://github.com/kunchenguid/no-mistakes/commit/4a84a153dbcba764c76d7113fd8a8d886e35e3d6))

## [1.60.1](https://github.com/kunchenguid/no-mistakes/compare/v1.60.0...v1.60.1) (2026-08-29)


### Bug Fixes

* **pipeline:** keep review fixes within authorized scope ([#892](https://github.com/kunchenguid/no-mistakes/issues/892)) ([f1f249d](https://github.com/kunchenguid/no-mistakes/commit/f1f249d26ef14507757a85273ab3244d3bf5e6c6))
* **pipeline:** safely publish CI repairs with proven continuity ([#887](https://github.com/kunchenguid/no-mistakes/issues/887)) ([5d5b650](https://github.com/kunchenguid/no-mistakes/commit/5d5b650300e51639c79f5516b4c8c11b4425b1c3))

## [1.60.0](https://github.com/kunchenguid/no-mistakes/compare/v1.59.3...v1.60.0) (2026-08-28)


### Features

* **pipeline:** ingest review comments and synchronize gate refs ([#873](https://github.com/kunchenguid/no-mistakes/issues/873)) ([605481b](https://github.com/kunchenguid/no-mistakes/commit/605481b9e3523fb7c11acf671826b22b8076b2fa))


### Bug Fixes

* **pipeline:** make native agent timeouts observable and bounded ([#877](https://github.com/kunchenguid/no-mistakes/issues/877)) ([dc45531](https://github.com/kunchenguid/no-mistakes/commit/dc4553128e4e29c78b7f5223daa9d9aabcca5471))

## [1.59.3](https://github.com/kunchenguid/no-mistakes/compare/v1.59.2...v1.59.3) (2026-08-27)


### Bug Fixes

* **update:** reap background update-check processes ([#858](https://github.com/kunchenguid/no-mistakes/issues/858)) ([06c6504](https://github.com/kunchenguid/no-mistakes/commit/06c65043ede499378ab8c524aff2e0f966806ab0))

## [1.59.2](https://github.com/kunchenguid/no-mistakes/compare/v1.59.1...v1.59.2) (2026-08-26)


### Bug Fixes

* **cli:** scope AXI run resolution to the current branch ([#850](https://github.com/kunchenguid/no-mistakes/issues/850)) ([10cb727](https://github.com/kunchenguid/no-mistakes/commit/10cb7270405d2dac5dafc50272c5886fa895b223))
* **pipeline:** recognize push provenance to allow pushing rebased pipeline generations ([#852](https://github.com/kunchenguid/no-mistakes/issues/852)) ([539f09a](https://github.com/kunchenguid/no-mistakes/commit/539f09a3ec81b73eeabc13380a08ca14d275e55f))
* **scm:** collapse superseded GitHub check runs ([#855](https://github.com/kunchenguid/no-mistakes/issues/855)) ([a59d667](https://github.com/kunchenguid/no-mistakes/commit/a59d6675a18d15cd44076a4c27786814a7a0ad15))

## [1.59.1](https://github.com/kunchenguid/no-mistakes/compare/v1.59.0...v1.59.1) (2026-08-26)


### Bug Fixes

* **agent:** harden isolated pipeline execution ([#844](https://github.com/kunchenguid/no-mistakes/issues/844)) ([9694fff](https://github.com/kunchenguid/no-mistakes/commit/9694fff3bb451a8a11e6abdf730e2b0d3ce530b3))
* **scm/gitlab:** drop unsupported --yes flag from glab mr update ([#841](https://github.com/kunchenguid/no-mistakes/issues/841)) ([3781331](https://github.com/kunchenguid/no-mistakes/commit/3781331358040154d56ed438d937efd104ebb512))

## [1.59.0](https://github.com/kunchenguid/no-mistakes/compare/v1.58.1...v1.59.0) (2026-08-25)


### Features

* **forgecontext:** route provider identity per repository with pinned logins ([#548](https://github.com/kunchenguid/no-mistakes/issues/548)) ([cc8d52a](https://github.com/kunchenguid/no-mistakes/commit/cc8d52a5126016a6f5fd4856ea185d1b00b92992))


### Bug Fixes

* **agent:** surface opencode's failed-turn error instead of empty output ([#772](https://github.com/kunchenguid/no-mistakes/issues/772)) ([cd5f5ba](https://github.com/kunchenguid/no-mistakes/commit/cd5f5ba286d4bc8d3623e1dcae11d75f593cd10b))

## [1.58.1](https://github.com/kunchenguid/no-mistakes/compare/v1.58.0...v1.58.1) (2026-08-23)


### Bug Fixes

* **pipeline:** redact home-directory paths from published PR content ([#831](https://github.com/kunchenguid/no-mistakes/issues/831)) ([c878873](https://github.com/kunchenguid/no-mistakes/commit/c878873c5573a7cff6ed8b780eb0e1c53a8d8fc7))
* **pipeline:** revalidate CI repairs before push ([#827](https://github.com/kunchenguid/no-mistakes/issues/827)) ([8dc5c15](https://github.com/kunchenguid/no-mistakes/commit/8dc5c158f8b43612c51911c2d7b58ac18356792e))

## [1.58.0](https://github.com/kunchenguid/no-mistakes/compare/v1.57.1...v1.58.0) (2026-08-23)


### Features

* add shared no-mistakes PR enforcement action ([#819](https://github.com/kunchenguid/no-mistakes/issues/819)) ([32d396a](https://github.com/kunchenguid/no-mistakes/commit/32d396ac0f29135daf7fcb9964aba9d5f4e796d6))
* **pipeline:** surface missing host permissions in test evidence ([#491](https://github.com/kunchenguid/no-mistakes/issues/491)) ([fb94645](https://github.com/kunchenguid/no-mistakes/commit/fb94645eef492602bd13593a3324dac93165424f))
* **scm:** add Gitea as a fifth SCM provider ([#789](https://github.com/kunchenguid/no-mistakes/issues/789)) ([c82cfe8](https://github.com/kunchenguid/no-mistakes/commit/c82cfe81d39d4746ef190cbadc1bb79a730a1a23))


### Bug Fixes

* **pipeline:** park CI step at ask-user gate on persistent check-read failures ([#654](https://github.com/kunchenguid/no-mistakes/issues/654)) ([c2a75d0](https://github.com/kunchenguid/no-mistakes/commit/c2a75d0b047f8002f3148606c3efa9061efca466))
* **pipeline:** retry GitHub Actions pre-run infrastructure failures ([#678](https://github.com/kunchenguid/no-mistakes/issues/678)) ([bbd769f](https://github.com/kunchenguid/no-mistakes/commit/bbd769f6e7712255db80f698d82d2d465de104c1))
* replace the running executable during Windows self-update ([#650](https://github.com/kunchenguid/no-mistakes/issues/650)) ([ea8ecb0](https://github.com/kunchenguid/no-mistakes/commit/ea8ecb0d17f2fde4666d03bd5a6fdc82ebe866e1))

## [1.57.1](https://github.com/kunchenguid/no-mistakes/compare/v1.57.0...v1.57.1) (2026-08-22)


### Bug Fixes

* make git fetch cancellation converge ([#752](https://github.com/kunchenguid/no-mistakes/issues/752)) ([22a32b2](https://github.com/kunchenguid/no-mistakes/commit/22a32b298ca1cb27436a046285dd2325a07f2ef2))

## [1.57.0](https://github.com/kunchenguid/no-mistakes/compare/v1.56.0...v1.57.0) (2026-08-22)


### Features

* **agent:** add Antigravity (agy) support ([#673](https://github.com/kunchenguid/no-mistakes/issues/673)) ([b00db34](https://github.com/kunchenguid/no-mistakes/commit/b00db34745732a8d478336839b89038ecaf0d820))
* **agent:** resume antigravity conversations for review-fixer sessions ([#812](https://github.com/kunchenguid/no-mistakes/issues/812)) ([9e6400c](https://github.com/kunchenguid/no-mistakes/commit/9e6400c80e9e87b8d46f7bcd3e30b4f9fdf6bc6a))
* **agent:** unify model and effort configuration ([#806](https://github.com/kunchenguid/no-mistakes/issues/806)) ([f2e9289](https://github.com/kunchenguid/no-mistakes/commit/f2e928949448f639371773ffdbea59b05c897a50))


### Bug Fixes

* **agent:** map agy thinking tokens and honor the terminal result response ([#808](https://github.com/kunchenguid/no-mistakes/issues/808)) ([287e8dc](https://github.com/kunchenguid/no-mistakes/commit/287e8dc94425da3ff4655c8ab3394a4efec6bbd7))
* **branchsync:** correct custody recovery eligibility ([#814](https://github.com/kunchenguid/no-mistakes/issues/814)) ([8685603](https://github.com/kunchenguid/no-mistakes/commit/868560348d3031c6ded6a7b122202cbae09317a9))
* **branchsync:** isolate and configure remote operation timeouts ([#684](https://github.com/kunchenguid/no-mistakes/issues/684)) ([8d6ebbf](https://github.com/kunchenguid/no-mistakes/commit/8d6ebbf9f338da98a9826366c9da3e6b817a5f98))
* **branchsync:** preserve recoverable pipeline custody ([#803](https://github.com/kunchenguid/no-mistakes/issues/803)) ([5b89741](https://github.com/kunchenguid/no-mistakes/commit/5b89741938fe956052d609360de42137011c4694))
* **pipeline:** bound every agent invocation by a timeout ([#810](https://github.com/kunchenguid/no-mistakes/issues/810)) ([4a5cec6](https://github.com/kunchenguid/no-mistakes/commit/4a5cec653861a0efa34b9efabda88d08bc22d68c))
* **pipeline:** bypass hooks for correction commits ([#796](https://github.com/kunchenguid/no-mistakes/issues/796)) ([595a32a](https://github.com/kunchenguid/no-mistakes/commit/595a32aacf8b999af56c13972f3152d6458e97c6))
* **pipeline:** prevent test agents from hanging runs ([#807](https://github.com/kunchenguid/no-mistakes/issues/807)) ([21f3793](https://github.com/kunchenguid/no-mistakes/commit/21f3793b910b631cdab309f60a1153895c77845e))
* **pr:** separate mixed evidence blocks ([#800](https://github.com/kunchenguid/no-mistakes/issues/800)) ([1217415](https://github.com/kunchenguid/no-mistakes/commit/12174153fea45d411644bbf57ef240ebba33fd73))
* **review:** bound stalled review agents ([#708](https://github.com/kunchenguid/no-mistakes/issues/708)) ([70d7d8c](https://github.com/kunchenguid/no-mistakes/commit/70d7d8cc160fafdb18eb78babecce26d7309c10a))
* **scm:** fail closed on invalid PR listings ([#470](https://github.com/kunchenguid/no-mistakes/issues/470)) ([88b322f](https://github.com/kunchenguid/no-mistakes/commit/88b322fe89123cb8c5c59df39cf7f1d9416ccb91))

## [1.56.0](https://github.com/kunchenguid/no-mistakes/compare/v1.55.1...v1.56.0) (2026-08-20)


### Features

* **agent:** add native Grok Build support ([4c58ac3](https://github.com/kunchenguid/no-mistakes/commit/4c58ac33096e24f75a9f70351c13a095d6237c52))
* **daemon:** place run worktrees per repository via worktree_roots ([7186c4b](https://github.com/kunchenguid/no-mistakes/commit/7186c4b2aecbbbda05d42dd69ee83d7362449bea))
* **scm:** add Forgejo provider support ([#718](https://github.com/kunchenguid/no-mistakes/issues/718)) ([5c7f815](https://github.com/kunchenguid/no-mistakes/commit/5c7f815fda370b5027e64f68506a4f7f2cef4b5e))


### Bug Fixes

* **agent:** harden stdin prompt delivery ([132fb10](https://github.com/kunchenguid/no-mistakes/commit/132fb1039221daeaa5cd163fe80a9f3c6e596aad))
* **agent:** prefer closed JSON fences over unclosed pi tails ([6dc07a4](https://github.com/kunchenguid/no-mistakes/commit/6dc07a4a90a7a2ac494cb9011224a8eb4dc37551))
* **agent:** support structured output with thinking models ([3ed3ca4](https://github.com/kunchenguid/no-mistakes/commit/3ed3ca46039645b3b6afb1648cb6cfdbbc0dda35))
* **daemon:** preserve open PR when daemon restarts during CI monitoring ([#374](https://github.com/kunchenguid/no-mistakes/issues/374)) ([53849a4](https://github.com/kunchenguid/no-mistakes/commit/53849a4f3cf8f1d36c16bea779219f875f45425c))
* **github:** include head workflow runs in CI readiness ([#616](https://github.com/kunchenguid/no-mistakes/issues/616)) ([628d688](https://github.com/kunchenguid/no-mistakes/commit/628d68854bef10592162023840790b0e0c33c9d4))
* **pipeline:** preserve existing PR's forge base branch for CI repair and rebase ([f345f6a](https://github.com/kunchenguid/no-mistakes/commit/f345f6ae81f178a109c35e66071c4a50df2a1916))
* **pipeline:** render Bitbucket Cloud PR bodies as no-HTML markdown ([abe6da6](https://github.com/kunchenguid/no-mistakes/commit/abe6da6559c9a60ab5796ce2be6e6a42efd1dc56))

## [1.55.1](https://github.com/kunchenguid/no-mistakes/compare/v1.55.0...v1.55.1) (2026-08-20)


### Bug Fixes

* **eval:** prevent display state mutations and clipped strata ([#787](https://github.com/kunchenguid/no-mistakes/issues/787)) ([a076b87](https://github.com/kunchenguid/no-mistakes/commit/a076b878bf74b7e0a97ae076a370d1665f88700d))
* **pipeline:** preserve declined finding decisions across runs ([#790](https://github.com/kunchenguid/no-mistakes/issues/790)) ([a4411ed](https://github.com/kunchenguid/no-mistakes/commit/a4411ed85175ff54d348e38f74a9fe1b5743944c))

## [1.55.0](https://github.com/kunchenguid/no-mistakes/compare/v1.54.0...v1.55.0) (2026-08-19)


### Features

* **cli:** improve eval sets repository and matrix display ([#784](https://github.com/kunchenguid/no-mistakes/issues/784)) ([3edab07](https://github.com/kunchenguid/no-mistakes/commit/3edab07028a3604b88772cdf9799962c83c5c635))

## [1.54.0](https://github.com/kunchenguid/no-mistakes/compare/v1.53.0...v1.54.0) (2026-08-19)


### Features

* **eval:** add dashboards and idempotent eval workflows ([#779](https://github.com/kunchenguid/no-mistakes/issues/779)) ([8facba5](https://github.com/kunchenguid/no-mistakes/commit/8facba5972fcb2a97c135253d8158aed731b4246))

## [1.53.0](https://github.com/kunchenguid/no-mistakes/compare/v1.52.0...v1.53.0) (2026-08-16)


### Features

* **eval:** label findings by recorded decision and match gold globally ([#753](https://github.com/kunchenguid/no-mistakes/issues/753)) ([f808d23](https://github.com/kunchenguid/no-mistakes/commit/f808d2389ff76d002d821a6f43999189f95fc102))

## [1.52.0](https://github.com/kunchenguid/no-mistakes/compare/v1.51.1...v1.52.0) (2026-08-15)


### Features

* **eval:** ingest confirmed post-PR misses as false-negative gold ([#744](https://github.com/kunchenguid/no-mistakes/issues/744)) ([f92b7bd](https://github.com/kunchenguid/no-mistakes/commit/f92b7bd6da88904d8066ba70181a4491312fe4fe))
* **eval:** pin gold-only holdout and merge-derived finding gold ([#739](https://github.com/kunchenguid/no-mistakes/issues/739)) ([dac4dc9](https://github.com/kunchenguid/no-mistakes/commit/dac4dc9bb34aea7a6074b5ff508046fa34de1085))
* **pipeline:** persist uncertified fixer commits for the next initial review ([#745](https://github.com/kunchenguid/no-mistakes/issues/745)) ([a68298e](https://github.com/kunchenguid/no-mistakes/commit/a68298ea66c248d04d0fffec76db3f1d7d18a402))
* **pipeline:** ungate review counterexample tracing and name silent-wrong-result risks ([#743](https://github.com/kunchenguid/no-mistakes/issues/743)) ([7cd86d4](https://github.com/kunchenguid/no-mistakes/commit/7cd86d4209ac79f4a0923b62c298524183f5d672))

## [1.51.1](https://github.com/kunchenguid/no-mistakes/compare/v1.51.0...v1.51.1) (2026-08-14)


### Bug Fixes

* **daemon:** move test evidence out of system temp storage ([#735](https://github.com/kunchenguid/no-mistakes/issues/735)) ([2498e75](https://github.com/kunchenguid/no-mistakes/commit/2498e75f6a075efc710b2cda18333a3a69986c7c))

## [1.51.0](https://github.com/kunchenguid/no-mistakes/compare/v1.50.0...v1.51.0) (2026-08-14)


### Features

* **eval:** score replay findings against human gold ([#726](https://github.com/kunchenguid/no-mistakes/issues/726)) ([a3954e1](https://github.com/kunchenguid/no-mistakes/commit/a3954e19f232b944bacfb2599faee946045d6671))

## [1.50.0](https://github.com/kunchenguid/no-mistakes/compare/v1.49.0...v1.50.0) (2026-08-12)


### Features

* **eval:** automatically collect an affordable local corpus ([#711](https://github.com/kunchenguid/no-mistakes/issues/711)) ([366dfce](https://github.com/kunchenguid/no-mistakes/commit/366dfce2673dbd4bc566c58ea6c6a4edb37c4576))

## [1.49.0](https://github.com/kunchenguid/no-mistakes/compare/v1.48.0...v1.49.0) (2026-08-11)


### Features

* **eval:** add local review evaluation toolkit ([#701](https://github.com/kunchenguid/no-mistakes/issues/701)) ([331ee93](https://github.com/kunchenguid/no-mistakes/commit/331ee9386f7a6765f7880313b01ca78a6b16983a))

## [1.48.0](https://github.com/kunchenguid/no-mistakes/compare/v1.47.0...v1.48.0) (2026-08-08)


### Features

* **db:** record build identity on run records ([#687](https://github.com/kunchenguid/no-mistakes/issues/687)) ([5fc7bc7](https://github.com/kunchenguid/no-mistakes/commit/5fc7bc7353f020f302f125a2534e874256580fa1))

## [1.47.0](https://github.com/kunchenguid/no-mistakes/compare/v1.46.0...v1.47.0) (2026-08-07)


### Features

* **evidence:** publish artifacts to an orphan branch ([#679](https://github.com/kunchenguid/no-mistakes/issues/679)) ([d37d9cc](https://github.com/kunchenguid/no-mistakes/commit/d37d9cc440d382542cc225c8dc2f290643d6e5e6))


### Bug Fixes

* **daemon:** reap lingering run-worktree processes that escape their process group ([#685](https://github.com/kunchenguid/no-mistakes/issues/685)) ([a385367](https://github.com/kunchenguid/no-mistakes/commit/a3853679302f2a953640de3ca07e70ebc7c0b77b))

## [1.46.0](https://github.com/kunchenguid/no-mistakes/compare/v1.45.4...v1.46.0) (2026-08-05)


### Features

* **pipeline:** add structured step attestations to PR bodies ([#670](https://github.com/kunchenguid/no-mistakes/issues/670)) ([aead596](https://github.com/kunchenguid/no-mistakes/commit/aead596d693ff116b9b1f1d72f810826911967e8))

## [1.45.4](https://github.com/kunchenguid/no-mistakes/compare/v1.45.3...v1.45.4) (2026-08-04)


### Bug Fixes

* **pipeline:** restore deterministic PR body sections ([#663](https://github.com/kunchenguid/no-mistakes/issues/663)) ([eda3d33](https://github.com/kunchenguid/no-mistakes/commit/eda3d335edd92922d30abf056a6a1b02315c5599))

## [1.45.3](https://github.com/kunchenguid/no-mistakes/compare/v1.45.2...v1.45.3) (2026-08-03)


### Bug Fixes

* **branchsync:** recover custody from contained rebased heads ([#649](https://github.com/kunchenguid/no-mistakes/issues/649)) ([73425eb](https://github.com/kunchenguid/no-mistakes/commit/73425eb4ecc88607a12b444c4dbd245d221cac92))
* **pipeline:** recognize green CI after successful rerun ([#647](https://github.com/kunchenguid/no-mistakes/issues/647)) ([1c1fe5c](https://github.com/kunchenguid/no-mistakes/commit/1c1fe5cc4ef2ff28367a3d0a2a3fa1e3f0fb0528))

## [1.45.2](https://github.com/kunchenguid/no-mistakes/compare/v1.45.1...v1.45.2) (2026-08-02)


### Bug Fixes

* **pipeline:** stop polling terminal cancelled CI checks ([#637](https://github.com/kunchenguid/no-mistakes/issues/637)) ([eb826b4](https://github.com/kunchenguid/no-mistakes/commit/eb826b4c5ff5d06b619f3344ecf014c7e7d31001))
* **update:** authenticate GitHub release requests ([#636](https://github.com/kunchenguid/no-mistakes/issues/636)) ([c0920cd](https://github.com/kunchenguid/no-mistakes/commit/c0920cd1675d562ee7d5e97a6b45d0cba82edde6))

## [1.45.1](https://github.com/kunchenguid/no-mistakes/compare/v1.45.0...v1.45.1) (2026-08-02)


### Bug Fixes

* **pipeline:** independently review automatic fixes ([#634](https://github.com/kunchenguid/no-mistakes/issues/634)) ([f2538db](https://github.com/kunchenguid/no-mistakes/commit/f2538db8c81127cffbd0da58574ee6275aa5a11a))

## [1.45.0](https://github.com/kunchenguid/no-mistakes/compare/v1.44.2...v1.45.0) (2026-08-02)


### Features

* **pipeline:** re-run provider-cancelled CI checks before escalating ([#595](https://github.com/kunchenguid/no-mistakes/issues/595)) ([1753783](https://github.com/kunchenguid/no-mistakes/commit/17537830a92de42e0b8c3848bfab8e2301be8923))


### Bug Fixes

* **cli:** confirm abort truth before releasing branch custody ([#631](https://github.com/kunchenguid/no-mistakes/issues/631)) ([a93dc8f](https://github.com/kunchenguid/no-mistakes/commit/a93dc8ff6a942d8d69fce97c3afc1bb11bf3fdc6))

## [1.44.2](https://github.com/kunchenguid/no-mistakes/compare/v1.44.1...v1.44.2) (2026-08-01)


### Bug Fixes

* **cimonitor:** require trusted no-CI evidence for readiness ([#628](https://github.com/kunchenguid/no-mistakes/issues/628)) ([90885ee](https://github.com/kunchenguid/no-mistakes/commit/90885ee7c8f60b5558a5896414d3f50e759ca5da))
* **daemon:** preserve run state under event stream pressure ([#626](https://github.com/kunchenguid/no-mistakes/issues/626)) ([58b52ee](https://github.com/kunchenguid/no-mistakes/commit/58b52eeec186466891e902590ee91f56c9b76508))

## [1.44.1](https://github.com/kunchenguid/no-mistakes/compare/v1.44.0...v1.44.1) (2026-08-01)


### Bug Fixes

* **daemon:** preserve intent provenance across reruns ([#624](https://github.com/kunchenguid/no-mistakes/issues/624)) ([7e336cb](https://github.com/kunchenguid/no-mistakes/commit/7e336cb8d748d796562ac73786e4708582622872))

## [1.44.0](https://github.com/kunchenguid/no-mistakes/compare/v1.43.0...v1.44.0) (2026-08-01)


### Features

* **pipeline:** scope review guidance to the paths a change touches ([#594](https://github.com/kunchenguid/no-mistakes/issues/594)) ([5f89e1f](https://github.com/kunchenguid/no-mistakes/commit/5f89e1f9233c20b28ac59bc689fa5a3df58cf027))


### Bug Fixes

* **branchsync:** prefer newer pushed descendants over stale custody ([#622](https://github.com/kunchenguid/no-mistakes/issues/622)) ([2d0fa98](https://github.com/kunchenguid/no-mistakes/commit/2d0fa98f9207451f739b046211ec1a32db4cb76d))

## [1.43.0](https://github.com/kunchenguid/no-mistakes/compare/v1.42.0...v1.43.0) (2026-07-30)


### Features

* **pipeline:** enforce behavior-based test guidance ([#607](https://github.com/kunchenguid/no-mistakes/issues/607)) ([df10389](https://github.com/kunchenguid/no-mistakes/commit/df1038941a4121fb5bfc3d2b3e99f2d8eab13586))


### Bug Fixes

* **daemon:** wait for process exit before restart ([#609](https://github.com/kunchenguid/no-mistakes/issues/609)) ([a7f32ee](https://github.com/kunchenguid/no-mistakes/commit/a7f32ee0f74a6bf329b7a54ab2f6764272f5a9ea))

## [1.42.0](https://github.com/kunchenguid/no-mistakes/compare/v1.41.2...v1.42.0) (2026-07-30)


### Features

* **agent:** neutralize Pi project context files ([#586](https://github.com/kunchenguid/no-mistakes/issues/586)) ([829ee34](https://github.com/kunchenguid/no-mistakes/commit/829ee34703bdc1d7cb216e6c33166803944f6f85))


### Bug Fixes

* **db:** finalize runs on terminal PR outcomes ([#570](https://github.com/kunchenguid/no-mistakes/issues/570)) ([62ab989](https://github.com/kunchenguid/no-mistakes/commit/62ab9899d7cd0ef0c0f1e171bc65ad916bcfa613))
* **gate:** refresh repository URLs at run start ([#582](https://github.com/kunchenguid/no-mistakes/issues/582)) ([e279099](https://github.com/kunchenguid/no-mistakes/commit/e279099c51a667f3d82b3025db88f6ba4736be15))
* **pipeline:** bind pushes to the reviewed commit ([#573](https://github.com/kunchenguid/no-mistakes/issues/573)) ([574e3aa](https://github.com/kunchenguid/no-mistakes/commit/574e3aa651b2ce9bd0bb51cc72eaaa223cb6d3ce))
* **pipeline:** enforce post-review HEAD continuity ([#574](https://github.com/kunchenguid/no-mistakes/issues/574)) ([88dc204](https://github.com/kunchenguid/no-mistakes/commit/88dc204f933bbccee5fd144f2fa1e74cb52704c2))
* **pipeline:** scope PR summaries to the final diff ([#605](https://github.com/kunchenguid/no-mistakes/issues/605)) ([c70992a](https://github.com/kunchenguid/no-mistakes/commit/c70992ad5896cd211e08bfc81ffa43ecce3fd885))

## [1.41.2](https://github.com/kunchenguid/no-mistakes/compare/v1.41.1...v1.41.2) (2026-07-24)


### Bug Fixes

* prevent recursive validation runs ([#567](https://github.com/kunchenguid/no-mistakes/issues/567)) ([a732435](https://github.com/kunchenguid/no-mistakes/commit/a7324354f8fd019ee359b99d82939ae7f433660f))

## [1.41.1](https://github.com/kunchenguid/no-mistakes/compare/v1.41.0...v1.41.1) (2026-07-23)


### Bug Fixes

* **daemon:** bound startup recovery and harden gate migration ([#562](https://github.com/kunchenguid/no-mistakes/issues/562)) ([680a268](https://github.com/kunchenguid/no-mistakes/commit/680a268947dd0d9fa58d279f1941e9ce56d41880))
* execute every PR body compliance event ([#558](https://github.com/kunchenguid/no-mistakes/issues/558)) ([912bc75](https://github.com/kunchenguid/no-mistakes/commit/912bc756a44c1b78fa29c5c9c2c722cf92f3aef8))
* stop AXI polling and bound daemon logs ([#565](https://github.com/kunchenguid/no-mistakes/issues/565)) ([83750b9](https://github.com/kunchenguid/no-mistakes/commit/83750b9c52fff8abae8d2f96d8e296186bad6eec))

## [1.41.0](https://github.com/kunchenguid/no-mistakes/compare/v1.40.3...v1.41.0) (2026-07-22)


### Features

* **pipeline:** assess durable bug fixes ([#550](https://github.com/kunchenguid/no-mistakes/issues/550)) ([92752c1](https://github.com/kunchenguid/no-mistakes/commit/92752c120c0cd071ce4ef04cf37caab7190e1049))


### Bug Fixes

* **e2e:** reclaim temporary daemons after interrupted runs ([#543](https://github.com/kunchenguid/no-mistakes/issues/543)) ([3d4691a](https://github.com/kunchenguid/no-mistakes/commit/3d4691aedba97d9f877c073e3e652a8fde69d574))

## [1.40.3](https://github.com/kunchenguid/no-mistakes/compare/v1.40.2...v1.40.3) (2026-07-22)


### Bug Fixes

* **gate:** make missing origin errors actionable ([#534](https://github.com/kunchenguid/no-mistakes/issues/534)) ([003b123](https://github.com/kunchenguid/no-mistakes/commit/003b123096fc18a48b9ee940102e01a1860ab850))
* **gate:** redact embedded credentials from stored upstream URLs and error surfaces ([#469](https://github.com/kunchenguid/no-mistakes/issues/469)) ([9111e12](https://github.com/kunchenguid/no-mistakes/commit/9111e12dc77240331e3178a983583af045e9d056))
* **paths:** guard default daemon root under go test ([#451](https://github.com/kunchenguid/no-mistakes/issues/451)) ([ba61aaa](https://github.com/kunchenguid/no-mistakes/commit/ba61aaa5a6451ca2b0191a063777c93c3e208bd1))
* **pipeline:** don't gate the test step on informational new-test-file findings ([#417](https://github.com/kunchenguid/no-mistakes/issues/417)) ([987bb66](https://github.com/kunchenguid/no-mistakes/commit/987bb668ff4b93076270cca9bbd7cdd107940c2e)), closes [#140](https://github.com/kunchenguid/no-mistakes/issues/140)
* **pipeline:** keep local Test validation targeted ([#540](https://github.com/kunchenguid/no-mistakes/issues/540)) ([d4d3e58](https://github.com/kunchenguid/no-mistakes/commit/d4d3e58cc3a1eb0c5734f57f43b6dd4537d3f6c4))

## [1.40.2](https://github.com/kunchenguid/no-mistakes/compare/v1.40.1...v1.40.2) (2026-07-21)


### Bug Fixes

* handle oversized Claude repair prompts ([#526](https://github.com/kunchenguid/no-mistakes/issues/526)) ([857885f](https://github.com/kunchenguid/no-mistakes/commit/857885f7bcbbaf862eed3fe67acae5abef52ec7c))
* **scm/github:** target known PR explicitly from bare gate repo ([#522](https://github.com/kunchenguid/no-mistakes/issues/522)) ([4ba40ae](https://github.com/kunchenguid/no-mistakes/commit/4ba40aee93e80f7e9ee82f510c12eb5d9e26f3ea))
* **scm:** resolve SSH host aliases for provider routing ([#520](https://github.com/kunchenguid/no-mistakes/issues/520)) ([18456e4](https://github.com/kunchenguid/no-mistakes/commit/18456e4ef6b59a649ed6c537ec670b397225b92c))

## [1.40.1](https://github.com/kunchenguid/no-mistakes/compare/v1.40.0...v1.40.1) (2026-07-20)


### Bug Fixes

* **cli:** keep AXI output readable with control bytes ([#523](https://github.com/kunchenguid/no-mistakes/issues/523)) ([37864fe](https://github.com/kunchenguid/no-mistakes/commit/37864fe1053d9065b64522b515745793e7412f95))
* **scm/azuredevops:** pass PR description via temp file ([#501](https://github.com/kunchenguid/no-mistakes/issues/501)) ([#510](https://github.com/kunchenguid/no-mistakes/issues/510)) ([2d10688](https://github.com/kunchenguid/no-mistakes/commit/2d10688c1753de85358ce6a74b72d90e696c4f05))

## [1.40.0](https://github.com/kunchenguid/no-mistakes/compare/v1.39.0...v1.40.0) (2026-07-18)


### Features

* **agent:** add Cursor as a first-class ACP alias ([#422](https://github.com/kunchenguid/no-mistakes/issues/422)) ([8abc1ed](https://github.com/kunchenguid/no-mistakes/commit/8abc1ed63b5cdef5aca31d4f17c7482aa4275750))
* **branchsync:** reconcile equivalent diverged sync heads ([#504](https://github.com/kunchenguid/no-mistakes/issues/504)) ([0a2c82f](https://github.com/kunchenguid/no-mistakes/commit/0a2c82f993b9467c5ab84992313dfd13b66830af))
* **config:** configure pipeline fix commit messages ([#511](https://github.com/kunchenguid/no-mistakes/issues/511)) ([be6921e](https://github.com/kunchenguid/no-mistakes/commit/be6921ef4f739b7e068ec3a315617f3df328f6b6))


### Bug Fixes

* **cli:** reattach active AXI runs by submitted head ([#514](https://github.com/kunchenguid/no-mistakes/issues/514)) ([26200ed](https://github.com/kunchenguid/no-mistakes/commit/26200ed06a7ae460396937e49410974f2d2ac81f))

## [1.39.0](https://github.com/kunchenguid/no-mistakes/compare/v1.38.1...v1.39.0) (2026-07-16)


### Features

* **branchsync:** recover custody for terminal pipeline-owned runs ([#502](https://github.com/kunchenguid/no-mistakes/issues/502)) ([0bca236](https://github.com/kunchenguid/no-mistakes/commit/0bca23626016105c0c6f56a702b5b7ec3a86f42a))

## [1.38.1](https://github.com/kunchenguid/no-mistakes/compare/v1.38.0...v1.38.1) (2026-07-16)


### Bug Fixes

* **pipeline:** use standard git credential env for steps ([#499](https://github.com/kunchenguid/no-mistakes/issues/499)) ([a87d451](https://github.com/kunchenguid/no-mistakes/commit/a87d4516381103722863ebbd29e3fc0aed61e591))

## [1.38.0](https://github.com/kunchenguid/no-mistakes/compare/v1.37.1...v1.38.0) (2026-07-16)


### Features

* **branchsync:** add guarded local branch synchronization ([#496](https://github.com/kunchenguid/no-mistakes/issues/496)) ([e9b4c14](https://github.com/kunchenguid/no-mistakes/commit/e9b4c14dfd6b444049e1d594b26e40124c4973a3))

## [1.37.1](https://github.com/kunchenguid/no-mistakes/compare/v1.37.0...v1.37.1) (2026-07-16)


### Bug Fixes

* **pipeline:** defer run-owned delivery findings ([#494](https://github.com/kunchenguid/no-mistakes/issues/494)) ([fc0845a](https://github.com/kunchenguid/no-mistakes/commit/fc0845a231628857a628b0f8818cc2a199c48eab))
* **pipeline:** reconcile parked CI gates ([#486](https://github.com/kunchenguid/no-mistakes/issues/486)) ([2bbbc14](https://github.com/kunchenguid/no-mistakes/commit/2bbbc143bd4520056e97957883a02615657b2a62))

## [1.37.0](https://github.com/kunchenguid/no-mistakes/compare/v1.36.0...v1.37.0) (2026-07-13)


### Features

* **agent:** record session-fidelity telemetry ([#457](https://github.com/kunchenguid/no-mistakes/issues/457)) ([8ec98db](https://github.com/kunchenguid/no-mistakes/commit/8ec98db2a39a054a90071dfd0c8175785c6343a9))
* **agent:** suppress project settings for gate agents ([#463](https://github.com/kunchenguid/no-mistakes/issues/463)) ([2d02c90](https://github.com/kunchenguid/no-mistakes/commit/2d02c90cc964c280a6b849380dab26d3224b4549))


### Bug Fixes

* **pipeline:** prevent clobbered HEAD from shipping unreviewed fixes ([#462](https://github.com/kunchenguid/no-mistakes/issues/462)) ([a7e71ea](https://github.com/kunchenguid/no-mistakes/commit/a7e71ea92f83ea4a597580dd4c30099d084f79de))

## [1.36.0](https://github.com/kunchenguid/no-mistakes/compare/v1.35.0...v1.36.0) (2026-07-12)


### Features

* Developer ID sign macOS release artifacts ([#455](https://github.com/kunchenguid/no-mistakes/issues/455)) ([776088d](https://github.com/kunchenguid/no-mistakes/commit/776088d179d06ebce78a932ab49373405fb35c0f))


### Bug Fixes

* **git:** resolve main repo root inside submodules ([#454](https://github.com/kunchenguid/no-mistakes/issues/454)) ([fc22899](https://github.com/kunchenguid/no-mistakes/commit/fc228993bd7c6ef873de01e07a57c69743dbdc5a))
* **pipeline:** enforce explicit intent during review ([#448](https://github.com/kunchenguid/no-mistakes/issues/448)) ([5b0cb40](https://github.com/kunchenguid/no-mistakes/commit/5b0cb40cccd7ee95a03c7199965dfd5c419bed08))
* **pipeline:** focus review fixer verification ([#453](https://github.com/kunchenguid/no-mistakes/issues/453)) ([bb0b6bd](https://github.com/kunchenguid/no-mistakes/commit/bb0b6bd6d1c6af9f74ca5c10c03866f85837fbc2))

## [1.35.0](https://github.com/kunchenguid/no-mistakes/compare/v1.34.2...v1.35.0) (2026-07-11)


### Features

* **pipeline:** reuse review sessions and streamline telemetry ([#444](https://github.com/kunchenguid/no-mistakes/issues/444)) ([48bd29f](https://github.com/kunchenguid/no-mistakes/commit/48bd29f6c04eef9876d4e85bf97af465de023df4))

## [1.34.2](https://github.com/kunchenguid/no-mistakes/compare/v1.34.1...v1.34.2) (2026-07-10)


### Bug Fixes

* **daemon:** require explicit daemon run argv, fail fast on dead socket ([#416](https://github.com/kunchenguid/no-mistakes/issues/416)) ([b876724](https://github.com/kunchenguid/no-mistakes/commit/b87672422163865f0e2dfcc3f1432887ccea2124))
* **git:** resolve gate hook paths robustly ([#383](https://github.com/kunchenguid/no-mistakes/issues/383)) ([df2db1e](https://github.com/kunchenguid/no-mistakes/commit/df2db1efd4d4d508679064481650195fb4b0b032))

## [1.34.1](https://github.com/kunchenguid/no-mistakes/compare/v1.34.0...v1.34.1) (2026-07-10)


### Bug Fixes

* **cli:** guard destructive daemon lifecycle commands against active runs ([#415](https://github.com/kunchenguid/no-mistakes/issues/415)) ([493fc69](https://github.com/kunchenguid/no-mistakes/commit/493fc69d62b3d6b841080233230ce90c5fcf7b6e))
* **config:** fail gate validation when no pipeline agent is runnable ([#437](https://github.com/kunchenguid/no-mistakes/issues/437)) ([3752c1a](https://github.com/kunchenguid/no-mistakes/commit/3752c1a0fb7b76ff40f83143eea799fbd6e7d5b0))
* **daemon:** bound IPC connect attempts with a configurable timeout ([#403](https://github.com/kunchenguid/no-mistakes/issues/403)) ([c663aee](https://github.com/kunchenguid/no-mistakes/commit/c663aeee95d34b07351c3a0fbd105acbfcf5ac3a))
* **update:** make --version a side-effect-free read-only probe ([#423](https://github.com/kunchenguid/no-mistakes/issues/423)) ([65e37bc](https://github.com/kunchenguid/no-mistakes/commit/65e37bcce93507fea3680abd28bcb9f0ace1b077))
* **winproc:** suppress console window flashing for child processes on windows ([#418](https://github.com/kunchenguid/no-mistakes/issues/418)) ([7625211](https://github.com/kunchenguid/no-mistakes/commit/7625211125c399c9665ff7e7edc1dd8aa17af075))

## [1.34.0](https://github.com/kunchenguid/no-mistakes/compare/v1.33.0...v1.34.0) (2026-07-07)


### Features

* **agent:** support ordered fallback agent lists ([#379](https://github.com/kunchenguid/no-mistakes/issues/379)) ([59278f1](https://github.com/kunchenguid/no-mistakes/commit/59278f156c670e568ca5b75d507746dd4ab92088))
* **cli:** surface AXI step activity and auto-fix diagnostics ([#413](https://github.com/kunchenguid/no-mistakes/issues/413)) ([6fcf9d5](https://github.com/kunchenguid/no-mistakes/commit/6fcf9d59df29facbcde28c5a4981187e9e2b5a90))
* **scm:** add GitHub Enterprise Server provider detection and host-prefixed slug ([#377](https://github.com/kunchenguid/no-mistakes/issues/377)) ([d4f9274](https://github.com/kunchenguid/no-mistakes/commit/d4f927462ad942ed9fd50bf065f14bd66e0c5e92))


### Bug Fixes

* **daemon:** enforce single-daemon ownership per NM_HOME ([#411](https://github.com/kunchenguid/no-mistakes/issues/411)) ([bbdf1f0](https://github.com/kunchenguid/no-mistakes/commit/bbdf1f0be8edd5c2917cb6bcc8cc6441d1e6a78f))
* **git:** name bare gate repos explicitly with --git-dir ([#384](https://github.com/kunchenguid/no-mistakes/issues/384)) ([7bd8384](https://github.com/kunchenguid/no-mistakes/commit/7bd83841c930d4de4d902a1f3af7bea6d7386e6c))
* **git:** write worktree identity per-worktree to avoid shared config.lock ([#385](https://github.com/kunchenguid/no-mistakes/issues/385)) ([95b4482](https://github.com/kunchenguid/no-mistakes/commit/95b4482d2aaae1235b105ba948a839a8b74a291b))

## [1.33.0](https://github.com/kunchenguid/no-mistakes/compare/v1.32.2...v1.33.0) (2026-07-03)


### Features

* **scm:** add Azure DevOps provider ([#369](https://github.com/kunchenguid/no-mistakes/issues/369)) ([78c7e60](https://github.com/kunchenguid/no-mistakes/commit/78c7e606ce598491d50e72bf532045f4684ca8b7))


### Bug Fixes

* **agent:** surface opencode StructuredOutputError instead of text-parsing prose ([#375](https://github.com/kunchenguid/no-mistakes/issues/375)) ([02009a8](https://github.com/kunchenguid/no-mistakes/commit/02009a8535761eb41f8dea07118e71f86c9f0644))
* **daemon:** detect stray daemons by resolved root before start ([#360](https://github.com/kunchenguid/no-mistakes/issues/360)) ([6c59484](https://github.com/kunchenguid/no-mistakes/commit/6c594845054c896a316bfc124489725624323d8b))
* **daemon:** forward proxy env vars into managed daemon service definitions ([#322](https://github.com/kunchenguid/no-mistakes/issues/322)) ([03f5157](https://github.com/kunchenguid/no-mistakes/commit/03f515777c16db8fab0a58ee9000da86d409e6f4))
* **gate:** resolve absolute bare repo dir in post-receive hook ([#269](https://github.com/kunchenguid/no-mistakes/issues/269)) ([#358](https://github.com/kunchenguid/no-mistakes/issues/358)) ([087fd27](https://github.com/kunchenguid/no-mistakes/commit/087fd279bb227e2d9f6112afb4c2d2a100f4fa8a))
* **git:** absolutize PWD in NonInteractiveEnv ([#381](https://github.com/kunchenguid/no-mistakes/issues/381)) ([a84593c](https://github.com/kunchenguid/no-mistakes/commit/a84593cd4fa622d9aef38788db9c20acb7da431c))
* **pipeline:** cap generated PR bodies safely ([#370](https://github.com/kunchenguid/no-mistakes/issues/370)) ([9059685](https://github.com/kunchenguid/no-mistakes/commit/9059685ad88e30554e5228fbb45ffd70f61caf00))

## [1.32.2](https://github.com/kunchenguid/no-mistakes/compare/v1.32.1...v1.32.2) (2026-06-28)


### Bug Fixes

* **agent:** reap agent process group on clean exit to prevent daemon OOM crash ([#357](https://github.com/kunchenguid/no-mistakes/issues/357)) ([bdd2e39](https://github.com/kunchenguid/no-mistakes/commit/bdd2e3932e6b49830c622ed00cf7b99635688fca))

## [1.32.1](https://github.com/kunchenguid/no-mistakes/compare/v1.32.0...v1.32.1) (2026-06-28)


### Bug Fixes

* **cli:** clarify stale CI monitor guidance ([#352](https://github.com/kunchenguid/no-mistakes/issues/352)) ([87b2abf](https://github.com/kunchenguid/no-mistakes/commit/87b2abf78888d8af738903415f5f4b58e61e2396))

## [1.32.0](https://github.com/kunchenguid/no-mistakes/compare/v1.31.2...v1.32.0) (2026-06-27)


### Features

* **scm:** detect self-hosted GitLab out of the box with glab v1.5x ([#346](https://github.com/kunchenguid/no-mistakes/issues/346)) ([42ae9c2](https://github.com/kunchenguid/no-mistakes/commit/42ae9c280e78299b7e161e2e83dfbe10bc1478a2))

## [1.31.2](https://github.com/kunchenguid/no-mistakes/compare/v1.31.1...v1.31.2) (2026-06-27)


### Bug Fixes

* **cli:** clarify AXI gate guidance ([#344](https://github.com/kunchenguid/no-mistakes/issues/344)) ([8ebc9eb](https://github.com/kunchenguid/no-mistakes/commit/8ebc9ebfa2f592da09d5c54f89b634e8a1ec8bf8))

## [1.31.1](https://github.com/kunchenguid/no-mistakes/compare/v1.31.0...v1.31.1) (2026-06-26)


### Bug Fixes

* **pipeline:** guard rebase and force-push safety ([#341](https://github.com/kunchenguid/no-mistakes/issues/341)) ([5efd0b2](https://github.com/kunchenguid/no-mistakes/commit/5efd0b2005dcf6cea17edaf4fe10d0e65b51fc0c))

## [1.31.0](https://github.com/kunchenguid/no-mistakes/compare/v1.30.2...v1.31.0) (2026-06-26)


### Features

* **agent:** add GitHub Copilot CLI agent backend ([#318](https://github.com/kunchenguid/no-mistakes/issues/318)) ([aedb3a1](https://github.com/kunchenguid/no-mistakes/commit/aedb3a1406e734a696ee1182af28e804e8314f07))
* **cli:** expose parked awaiting-agent status ([#329](https://github.com/kunchenguid/no-mistakes/issues/329)) ([57a62da](https://github.com/kunchenguid/no-mistakes/commit/57a62da91d7089f80d92fc6f4373a49f1fe73319))


### Bug Fixes

* keep CI monitors active and abortable by run id ([#316](https://github.com/kunchenguid/no-mistakes/issues/316)) ([0e07573](https://github.com/kunchenguid/no-mistakes/commit/0e075737b0d55c3e8479b07991a7fd221c1264d1))

## [1.30.2](https://github.com/kunchenguid/no-mistakes/compare/v1.30.1...v1.30.2) (2026-06-21)


### Bug Fixes

* **security:** load repo config from default branch, not pushed SHA (supply-chain RCE) ([#297](https://github.com/kunchenguid/no-mistakes/issues/297)) ([21ff425](https://github.com/kunchenguid/no-mistakes/commit/21ff425c7e8c2dd3dda6149cbd47d32b8c7b5da7))

## [1.30.1](https://github.com/kunchenguid/no-mistakes/compare/v1.30.0...v1.30.1) (2026-06-21)


### Bug Fixes

* **agent:** kill child process group on cancel (no orphan subprocesses) ([#300](https://github.com/kunchenguid/no-mistakes/issues/300)) ([19045f6](https://github.com/kunchenguid/no-mistakes/commit/19045f6e04251f9b746467dcc6ad372cb4658f42))

## [1.30.0](https://github.com/kunchenguid/no-mistakes/compare/v1.29.1...v1.30.0) (2026-06-21)


### Features

* **git:** support GitHub fork routing ([#306](https://github.com/kunchenguid/no-mistakes/issues/306)) ([7974313](https://github.com/kunchenguid/no-mistakes/commit/79743139e5930ea1f61cee5e2733b0341a2081eb))

## [1.29.1](https://github.com/kunchenguid/no-mistakes/compare/v1.29.0...v1.29.1) (2026-06-13)


### Bug Fixes

* **cli:** keep AXI runs branch-aware ([#288](https://github.com/kunchenguid/no-mistakes/issues/288)) ([94afd17](https://github.com/kunchenguid/no-mistakes/commit/94afd170f44855aa55a782a9e3cbf6a64195ab35))

## [1.29.0](https://github.com/kunchenguid/no-mistakes/compare/v1.28.1...v1.29.0) (2026-06-12)


### Features

* **cli:** install agent skill at user level ([#284](https://github.com/kunchenguid/no-mistakes/issues/284)) ([f6760aa](https://github.com/kunchenguid/no-mistakes/commit/f6760aa115aaa3ea3efdb4402383af429ad5aaba))

## [1.28.1](https://github.com/kunchenguid/no-mistakes/compare/v1.28.0...v1.28.1) (2026-06-11)


### Bug Fixes

* **skill:** mark installed skills internal ([#279](https://github.com/kunchenguid/no-mistakes/issues/279)) ([d7878f7](https://github.com/kunchenguid/no-mistakes/commit/d7878f7184d476cb3ac2cfbbb06e7abb019694a3))

## [1.28.0](https://github.com/kunchenguid/no-mistakes/compare/v1.27.3...v1.28.0) (2026-06-10)


### Features

* **cli:** report applied fixes in successful AXI output ([#274](https://github.com/kunchenguid/no-mistakes/issues/274)) ([8271fef](https://github.com/kunchenguid/no-mistakes/commit/8271fef7b9852acbb4f2a8b8cedcfb4a061b3892))

## [1.27.3](https://github.com/kunchenguid/no-mistakes/compare/v1.27.2...v1.27.3) (2026-06-10)


### Bug Fixes

* **cli:** clarify pipeline-owned finding fixes ([#272](https://github.com/kunchenguid/no-mistakes/issues/272)) ([e6d46fd](https://github.com/kunchenguid/no-mistakes/commit/e6d46fd6cb120afe1da946822be8186f9d13d51b))

## [1.27.2](https://github.com/kunchenguid/no-mistakes/compare/v1.27.1...v1.27.2) (2026-06-09)


### Bug Fixes

* **gate:** reattach init after repo directory rename ([#270](https://github.com/kunchenguid/no-mistakes/issues/270)) ([a2f4fc2](https://github.com/kunchenguid/no-mistakes/commit/a2f4fc2afaa6fdff03d0854024703da10b14b498))

## [1.27.1](https://github.com/kunchenguid/no-mistakes/compare/v1.27.0...v1.27.1) (2026-06-09)


### Bug Fixes

* **document,review:** correct spelling errors (unparseable -&gt; unparsable, funcitonal -&gt; functional) ([#262](https://github.com/kunchenguid/no-mistakes/issues/262)) ([de69d5e](https://github.com/kunchenguid/no-mistakes/commit/de69d5e9881865c5da878044b58804ae10c2db83))

## [1.27.0](https://github.com/kunchenguid/no-mistakes/compare/v1.26.1...v1.27.0) (2026-06-08)


### Features

* **skill:** support task-first no-mistakes invocation ([#259](https://github.com/kunchenguid/no-mistakes/issues/259)) ([831c2c1](https://github.com/kunchenguid/no-mistakes/commit/831c2c159e9578b0425183fc472134b3fe4770b8))

## [1.26.1](https://github.com/kunchenguid/no-mistakes/compare/v1.26.0...v1.26.1) (2026-06-08)


### Bug Fixes

* **scm:** make GitHub operations repo-aware ([#256](https://github.com/kunchenguid/no-mistakes/issues/256)) ([5964ad9](https://github.com/kunchenguid/no-mistakes/commit/5964ad9d521860f314fb1c992b8fa7870db59fc3))

## [1.26.0](https://github.com/kunchenguid/no-mistakes/compare/v1.25.1...v1.26.0) (2026-06-08)


### Features

* **cli:** emit AXI pageview telemetry ([#252](https://github.com/kunchenguid/no-mistakes/issues/252)) ([ba97def](https://github.com/kunchenguid/no-mistakes/commit/ba97def4daaa4389b864685400759b91bdd96d14))

## [1.25.1](https://github.com/kunchenguid/no-mistakes/compare/v1.25.0...v1.25.1) (2026-06-08)


### Bug Fixes

* **skill:** escalate ask-user findings to users ([#248](https://github.com/kunchenguid/no-mistakes/issues/248)) ([c015392](https://github.com/kunchenguid/no-mistakes/commit/c015392d7d0e4c59ca6f887c9547186105684da3))
* **skill:** improve intent guidance completeness ([#250](https://github.com/kunchenguid/no-mistakes/issues/250)) ([4cebf97](https://github.com/kunchenguid/no-mistakes/commit/4cebf97fdb570d023b2b536ad8c8832e1e557575))
* **skill:** install skills through symlinked bases ([#251](https://github.com/kunchenguid/no-mistakes/issues/251)) ([3d285e7](https://github.com/kunchenguid/no-mistakes/commit/3d285e792dbe8a9d639f8600766a897ecb3ad541))

## [1.25.0](https://github.com/kunchenguid/no-mistakes/compare/v1.24.0...v1.25.0) (2026-06-07)


### Features

* auto-resolve actionable findings in yolo mode ([#246](https://github.com/kunchenguid/no-mistakes/issues/246)) ([1c99c4c](https://github.com/kunchenguid/no-mistakes/commit/1c99c4ce97d591fc4e7300c699389973b78b1c4b))
* **tui:** show checks-passed CI monitoring state ([#245](https://github.com/kunchenguid/no-mistakes/issues/245)) ([4d741be](https://github.com/kunchenguid/no-mistakes/commit/4d741bedf07a9ea6171089150d699e7e83174e8b))


### Bug Fixes

* **cli:** stop axi drive after CI checks pass ([#247](https://github.com/kunchenguid/no-mistakes/issues/247)) ([badf49f](https://github.com/kunchenguid/no-mistakes/commit/badf49f690f896e41a2d71fe59218f049260167f))
* **gate:** make init idempotent ([#243](https://github.com/kunchenguid/no-mistakes/issues/243)) ([0e1a08b](https://github.com/kunchenguid/no-mistakes/commit/0e1a08be7077117864faa854f9cdf08a1590c3e6))

## [1.24.0](https://github.com/kunchenguid/no-mistakes/compare/v1.23.1...v1.24.0) (2026-06-07)


### Features

* **cli:** add AXI agent command surface ([#241](https://github.com/kunchenguid/no-mistakes/issues/241)) ([d3a54e0](https://github.com/kunchenguid/no-mistakes/commit/d3a54e0050ee279b1aba9315be0fc4698ee020ee))

## [1.23.1](https://github.com/kunchenguid/no-mistakes/compare/v1.23.0...v1.23.1) (2026-06-07)


### Bug Fixes

* **pipeline:** keep monitoring open PRs after CI passes ([#240](https://github.com/kunchenguid/no-mistakes/issues/240)) ([41a03e2](https://github.com/kunchenguid/no-mistakes/commit/41a03e2a635c8a10d3d4b1de546fad4670464501))
* **update:** warn before updating with active runs ([#238](https://github.com/kunchenguid/no-mistakes/issues/238)) ([15951e1](https://github.com/kunchenguid/no-mistakes/commit/15951e122babd12afe6c3dcaf96816eae162cac0))

## [1.23.0](https://github.com/kunchenguid/no-mistakes/compare/v1.22.3...v1.23.0) (2026-06-06)


### Features

* **pipeline:** store test evidence in repos ([#235](https://github.com/kunchenguid/no-mistakes/issues/235)) ([ec6d7dc](https://github.com/kunchenguid/no-mistakes/commit/ec6d7dc34d7ae09279d483f185c9d47bbf10c66a))

## [1.22.3](https://github.com/kunchenguid/no-mistakes/compare/v1.22.2...v1.22.3) (2026-06-05)


### Bug Fixes

* **pipeline:** include step error output in diagnostics ([#233](https://github.com/kunchenguid/no-mistakes/issues/233)) ([bc8bd5a](https://github.com/kunchenguid/no-mistakes/commit/bc8bd5ac62cc5934bbf1ef276c20b0b1725dc38f))

## [1.22.2](https://github.com/kunchenguid/no-mistakes/compare/v1.22.1...v1.22.2) (2026-06-04)


### Bug Fixes

* **agent:** disable interactive git prompts ([#231](https://github.com/kunchenguid/no-mistakes/issues/231)) ([348390d](https://github.com/kunchenguid/no-mistakes/commit/348390d4316b51799ecdd618a7326265e417cee0))

## [1.22.1](https://github.com/kunchenguid/no-mistakes/compare/v1.22.0...v1.22.1) (2026-05-29)


### Bug Fixes

* **agent:** steer pipeline agents away from system writes ([#229](https://github.com/kunchenguid/no-mistakes/issues/229)) ([9f88c13](https://github.com/kunchenguid/no-mistakes/commit/9f88c1339af4cd7647d3de0eb5ce30fd7a656f71))

## [1.22.0](https://github.com/kunchenguid/no-mistakes/compare/v1.21.6...v1.22.0) (2026-05-28)


### Features

* **tui:** add yolo auto-approval mode ([#227](https://github.com/kunchenguid/no-mistakes/issues/227)) ([570c9f9](https://github.com/kunchenguid/no-mistakes/commit/570c9f9d8694c04c5a19219f5ac5f14f9301be34))

## [1.21.6](https://github.com/kunchenguid/no-mistakes/compare/v1.21.5...v1.21.6) (2026-05-28)


### Bug Fixes

* **pipeline:** let document step fix documentation gaps directly ([#226](https://github.com/kunchenguid/no-mistakes/issues/226)) ([82974e9](https://github.com/kunchenguid/no-mistakes/commit/82974e9dd84fdb48a2864eaa994c12f176ce7382))
* **tui:** keep fix review row within width ([#224](https://github.com/kunchenguid/no-mistakes/issues/224)) ([abb1d9a](https://github.com/kunchenguid/no-mistakes/commit/abb1d9a285f998e3c4761d832688b112795ddbbc))

## [1.21.5](https://github.com/kunchenguid/no-mistakes/compare/v1.21.4...v1.21.5) (2026-05-27)


### Bug Fixes

* **pipeline:** embed text evidence in PR summaries ([#222](https://github.com/kunchenguid/no-mistakes/issues/222)) ([4eb3dd9](https://github.com/kunchenguid/no-mistakes/commit/4eb3dd9b1cc3bf0704c7981fc665852f0bba6f2a))
* **pipeline:** keep inline code prose in PR summaries ([#220](https://github.com/kunchenguid/no-mistakes/issues/220)) ([94a7361](https://github.com/kunchenguid/no-mistakes/commit/94a736185220f774fa2ea49921d54b11b3c0a89c))
* **pipeline:** narrate PR auto-fix summaries ([#223](https://github.com/kunchenguid/no-mistakes/issues/223)) ([902c0c5](https://github.com/kunchenguid/no-mistakes/commit/902c0c581cfbd01cc4f244f751c676a2bb64cf7e))

## [1.21.4](https://github.com/kunchenguid/no-mistakes/compare/v1.21.3...v1.21.4) (2026-05-27)


### Bug Fixes

* **agent:** extend managed server health timeout ([#218](https://github.com/kunchenguid/no-mistakes/issues/218)) ([403b142](https://github.com/kunchenguid/no-mistakes/commit/403b142362d4dbeb71dbac2c788febb1f4cb7233))

## [1.21.3](https://github.com/kunchenguid/no-mistakes/compare/v1.21.2...v1.21.3) (2026-05-23)


### Bug Fixes

* **shellenv:** retry degraded daemon environment fallback ([#216](https://github.com/kunchenguid/no-mistakes/issues/216)) ([14cd1dd](https://github.com/kunchenguid/no-mistakes/commit/14cd1dd3f0d64d9cbdb3d86c6f5318b650549ff6))

## [1.21.2](https://github.com/kunchenguid/no-mistakes/compare/v1.21.1...v1.21.2) (2026-05-23)


### Bug Fixes

* **pipeline:** preserve local test evidence in PR summaries ([#214](https://github.com/kunchenguid/no-mistakes/issues/214)) ([09147b2](https://github.com/kunchenguid/no-mistakes/commit/09147b23f53f7a07cb910e5e50dede0aec8dbc3c))

## [1.21.1](https://github.com/kunchenguid/no-mistakes/compare/v1.21.0...v1.21.1) (2026-05-21)


### Bug Fixes

* **pipeline:** ignore deleted files for intent matching ([#212](https://github.com/kunchenguid/no-mistakes/issues/212)) ([ca17d1e](https://github.com/kunchenguid/no-mistakes/commit/ca17d1ed2db2c58c066fb0c018ebcc9b7b253f2c))

## [1.21.0](https://github.com/kunchenguid/no-mistakes/compare/v1.20.1...v1.21.0) (2026-05-19)


### Features

* **intent:** support Pi transcript reading ([#210](https://github.com/kunchenguid/no-mistakes/issues/210)) ([f21f1f6](https://github.com/kunchenguid/no-mistakes/commit/f21f1f6984070017030649094d6b57053ea8a177))

## [1.20.1](https://github.com/kunchenguid/no-mistakes/compare/v1.20.0...v1.20.1) (2026-05-18)


### Bug Fixes

* **intent:** log accepted candidates only ([#209](https://github.com/kunchenguid/no-mistakes/issues/209)) ([c04a2a7](https://github.com/kunchenguid/no-mistakes/commit/c04a2a7ee806b192a99c1c8073358ff9938527ee))
* **pipeline:** extend intent extraction timeout ([#206](https://github.com/kunchenguid/no-mistakes/issues/206)) ([90a1829](https://github.com/kunchenguid/no-mistakes/commit/90a1829a68a61adef7bf18af87e283140181e0cb))
* **pipeline:** render PR testing summaries as prose ([#208](https://github.com/kunchenguid/no-mistakes/issues/208)) ([6e4d7e1](https://github.com/kunchenguid/no-mistakes/commit/6e4d7e1c5ead3b75cf2265b490afd06c8c05ef5d))

## [1.20.0](https://github.com/kunchenguid/no-mistakes/compare/v1.19.3...v1.20.0) (2026-05-16)


### Features

* **intent:** disambiguate ambiguous session matches ([#204](https://github.com/kunchenguid/no-mistakes/issues/204)) ([f784c80](https://github.com/kunchenguid/no-mistakes/commit/f784c8052239b8f9c9e3fe08abe349c223cc6ab8))

## [1.19.3](https://github.com/kunchenguid/no-mistakes/compare/v1.19.2...v1.19.3) (2026-05-16)


### Bug Fixes

* **update:** confirm daemon takeover before replacing running daemon ([#200](https://github.com/kunchenguid/no-mistakes/issues/200)) ([5fd0cf2](https://github.com/kunchenguid/no-mistakes/commit/5fd0cf254e9f9dc31b5d478514c03cdf313e833c))

## [1.19.2](https://github.com/kunchenguid/no-mistakes/compare/v1.19.1...v1.19.2) (2026-05-16)


### Bug Fixes

* **intent:** improve transcript session matching ([#201](https://github.com/kunchenguid/no-mistakes/issues/201)) ([fac4966](https://github.com/kunchenguid/no-mistakes/commit/fac496655b8a374add73583e47a9b8d7133c0034))

## [1.19.1](https://github.com/kunchenguid/no-mistakes/compare/v1.19.0...v1.19.1) (2026-05-15)


### Bug Fixes

* **pipeline:** compact PR testing evidence ([#198](https://github.com/kunchenguid/no-mistakes/issues/198)) ([edc7dc3](https://github.com/kunchenguid/no-mistakes/commit/edc7dc315dcac735a7d269c7b4eaf96edbf6c8b9))

## [1.19.0](https://github.com/kunchenguid/no-mistakes/compare/v1.18.3...v1.19.0) (2026-05-15)


### Features

* **pipeline:** surface intent-based test evidence ([#196](https://github.com/kunchenguid/no-mistakes/issues/196)) ([7d2880d](https://github.com/kunchenguid/no-mistakes/commit/7d2880deb49d6e47cb691d68f068e102801a711b))

## [1.18.3](https://github.com/kunchenguid/no-mistakes/compare/v1.18.2...v1.18.3) (2026-05-14)


### Bug Fixes

* **tui:** show completed fix progress counts ([#194](https://github.com/kunchenguid/no-mistakes/issues/194)) ([fdc4dea](https://github.com/kunchenguid/no-mistakes/commit/fdc4dea9b2944460f54be6447570d580b868c325))

## [1.18.2](https://github.com/kunchenguid/no-mistakes/compare/v1.18.1...v1.18.2) (2026-05-14)


### Bug Fixes

* **pipeline:** commit no-config lint agent fixes ([#192](https://github.com/kunchenguid/no-mistakes/issues/192)) ([c900d8d](https://github.com/kunchenguid/no-mistakes/commit/c900d8d9a80e63c6182a36b5860b42d91f7da9e9))

## [1.18.1](https://github.com/kunchenguid/no-mistakes/compare/v1.18.0...v1.18.1) (2026-05-14)


### Bug Fixes

* **pipeline:** report live fix progress accurately ([#190](https://github.com/kunchenguid/no-mistakes/issues/190)) ([e85c2b6](https://github.com/kunchenguid/no-mistakes/commit/e85c2b6b25a83e2aa38bac56aea461ae854aec36))

## [1.18.0](https://github.com/kunchenguid/no-mistakes/compare/v1.17.1...v1.18.0) (2026-05-14)


### Features

* **tui:** show fixed finding progress in pipeline rows ([#189](https://github.com/kunchenguid/no-mistakes/issues/189)) ([45f6aba](https://github.com/kunchenguid/no-mistakes/commit/45f6aba6762df563bac631fc26e352a7caa1f00d))


### Bug Fixes

* **intent:** read camelCase tool file paths ([#187](https://github.com/kunchenguid/no-mistakes/issues/187)) ([3ddbb1e](https://github.com/kunchenguid/no-mistakes/commit/3ddbb1e3b136f6924a604eaa4802362b34600a92))

## [1.17.1](https://github.com/kunchenguid/no-mistakes/compare/v1.17.0...v1.17.1) (2026-05-13)


### Bug Fixes

* **conventional:** infer release types for non-conventional titles ([#185](https://github.com/kunchenguid/no-mistakes/issues/185)) ([1b84147](https://github.com/kunchenguid/no-mistakes/commit/1b8414745658952d42cfc3af3a1b9a6f4f86960f))

## [1.17.0](https://github.com/kunchenguid/no-mistakes/compare/v1.16.0...v1.17.0) (2026-05-11)


### Features

* **pipeline:** prefer root-cause fix prompts ([#182](https://github.com/kunchenguid/no-mistakes/issues/182)) ([865e9ba](https://github.com/kunchenguid/no-mistakes/commit/865e9ba748219f90be0583be643f04984b622a9c))


### Bug Fixes

* **pipeline:** use workdir for intent git state ([#183](https://github.com/kunchenguid/no-mistakes/issues/183)) ([8b9238f](https://github.com/kunchenguid/no-mistakes/commit/8b9238f05212e8c5a47a12023b42c3f56a26772c))

## [1.16.0](https://github.com/kunchenguid/no-mistakes/compare/v1.15.0...v1.16.0) (2026-05-10)


### Features

* **cli:** add usage stats command ([#179](https://github.com/kunchenguid/no-mistakes/issues/179)) ([990b26c](https://github.com/kunchenguid/no-mistakes/commit/990b26cb8e405d83f03d33e16be7a46fe4d3ea20))

## [1.15.0](https://github.com/kunchenguid/no-mistakes/compare/v1.14.0...v1.15.0) (2026-05-10)


### Features

* **pipeline:** add intent extraction as a pipeline step ([#175](https://github.com/kunchenguid/no-mistakes/issues/175)) ([78c9e7d](https://github.com/kunchenguid/no-mistakes/commit/78c9e7d7d4d5d5e836f3508e193dc9c86ac04e2e))
* **pipeline:** add PR intent sections ([#177](https://github.com/kunchenguid/no-mistakes/issues/177)) ([d7eb261](https://github.com/kunchenguid/no-mistakes/commit/d7eb261b27b04425e70fd41e155ef817d7240152))


### Bug Fixes

* **pipeline:** handle orphaned intent base SHAs ([#178](https://github.com/kunchenguid/no-mistakes/issues/178)) ([e710e3c](https://github.com/kunchenguid/no-mistakes/commit/e710e3c2e582397c418ae905a44ff30809ca57a2))

## [1.14.0](https://github.com/kunchenguid/no-mistakes/compare/v1.13.1...v1.14.0) (2026-05-09)


### Features

* **intent:** add transcript-based intent extraction ([#173](https://github.com/kunchenguid/no-mistakes/issues/173)) ([5f0301d](https://github.com/kunchenguid/no-mistakes/commit/5f0301d75b061978c16dd6938f5646339c9e57ef))

## [1.13.1](https://github.com/kunchenguid/no-mistakes/compare/v1.13.0...v1.13.1) (2026-05-06)


### Bug Fixes

* **daemon:** refresh managed hooks during recovery ([#171](https://github.com/kunchenguid/no-mistakes/issues/171)) ([13a91c2](https://github.com/kunchenguid/no-mistakes/commit/13a91c275d7549d82fc4ede2d4cc4a0d3336e67b))

## [1.13.0](https://github.com/kunchenguid/no-mistakes/compare/v1.12.1...v1.13.0) (2026-05-05)


### Features

* **cli:** add per-run pipeline step skipping ([#169](https://github.com/kunchenguid/no-mistakes/issues/169)) ([5992808](https://github.com/kunchenguid/no-mistakes/commit/59928089f495d7c1731cd784202fa7131098337f))

## [1.12.1](https://github.com/kunchenguid/no-mistakes/compare/v1.12.0...v1.12.1) (2026-05-04)


### Bug Fixes

* kunchenguid/no-mistakes[#164](https://github.com/kunchenguid/no-mistakes/issues/164) ([#167](https://github.com/kunchenguid/no-mistakes/issues/167)) ([7c1e01c](https://github.com/kunchenguid/no-mistakes/commit/7c1e01c52b155b45a69d44ef7f05d23173f0bf26))

## [1.12.0](https://github.com/kunchenguid/no-mistakes/compare/v1.11.0...v1.12.0) (2026-05-03)


### Features

* **agent:** add ACP target support via acpx ([#165](https://github.com/kunchenguid/no-mistakes/issues/165)) ([e6db093](https://github.com/kunchenguid/no-mistakes/commit/e6db09381ca1d64725427006ea960bc1ea827b15))

## [1.11.0](https://github.com/kunchenguid/no-mistakes/compare/v1.10.8...v1.11.0) (2026-04-30)


### Features

* **agent:** add Pi agent support ([#161](https://github.com/kunchenguid/no-mistakes/issues/161)) ([9048a93](https://github.com/kunchenguid/no-mistakes/commit/9048a934651ba784aff44d0727ae5142329bb143))

## [1.10.8](https://github.com/kunchenguid/no-mistakes/compare/v1.10.7...v1.10.8) (2026-04-27)


### Bug Fixes

* **agent:** retry transient invocation failures ([#159](https://github.com/kunchenguid/no-mistakes/issues/159)) ([ebdaac7](https://github.com/kunchenguid/no-mistakes/commit/ebdaac7afaddf88f77deaf0d21dce3e3c35248ea))

## [1.10.7](https://github.com/kunchenguid/no-mistakes/compare/v1.10.6...v1.10.7) (2026-04-27)


### Bug Fixes

* **telemetry:** use self-hosted Umami defaults ([#157](https://github.com/kunchenguid/no-mistakes/issues/157)) ([efef934](https://github.com/kunchenguid/no-mistakes/commit/efef934ba9ec451ac3389f2f069caa9e6bf43287))

## [1.10.6](https://github.com/kunchenguid/no-mistakes/compare/v1.10.5...v1.10.6) (2026-04-27)


### Bug Fixes

* **telemetry:** reduce event data volume ([#155](https://github.com/kunchenguid/no-mistakes/issues/155)) ([0b8c6a0](https://github.com/kunchenguid/no-mistakes/commit/0b8c6a036ed09244ce04cad870c3cdaf296d022f))

## [1.10.5](https://github.com/kunchenguid/no-mistakes/compare/v1.10.4...v1.10.5) (2026-04-25)


### Bug Fixes

* **update:** resolve beta releases from tags ([#152](https://github.com/kunchenguid/no-mistakes/issues/152)) ([e2558ba](https://github.com/kunchenguid/no-mistakes/commit/e2558baeb9761160a6966844689808587b7fbeeb))

## [1.10.4](https://github.com/kunchenguid/no-mistakes/compare/v1.10.3...v1.10.4) (2026-04-25)


### Bug Fixes

* **daemon:** retry busy launchctl bootstrap ([#150](https://github.com/kunchenguid/no-mistakes/issues/150)) ([40412a8](https://github.com/kunchenguid/no-mistakes/commit/40412a871bcff44802430b9d8406f1b67d945f1f))

## [1.10.3](https://github.com/kunchenguid/no-mistakes/compare/v1.10.2...v1.10.3) (2026-04-24)


### Bug Fixes

* **daemon:** refresh managed services with stable PATH ([#148](https://github.com/kunchenguid/no-mistakes/issues/148)) ([cac217f](https://github.com/kunchenguid/no-mistakes/commit/cac217f6a931bd0afcde6379cc310bf995285464))

## [1.10.2](https://github.com/kunchenguid/no-mistakes/compare/v1.10.1...v1.10.2) (2026-04-24)


### Bug Fixes

* **agent:** harden structured JSON fallback parsing ([#144](https://github.com/kunchenguid/no-mistakes/issues/144)) ([21449db](https://github.com/kunchenguid/no-mistakes/commit/21449dbdcffabe35bc6c34b4c39fdb6ba2a5fae4))
* **pipeline:** make CI auto-fix retry after reruns reliably ([#145](https://github.com/kunchenguid/no-mistakes/issues/145)) ([e7320c7](https://github.com/kunchenguid/no-mistakes/commit/e7320c70135df494daeb0fe61a41001de46f3e92))

## [1.10.1](https://github.com/kunchenguid/no-mistakes/compare/v1.10.0...v1.10.1) (2026-04-23)


### Bug Fixes

* **agent:** support Codex output schema parsing ([#141](https://github.com/kunchenguid/no-mistakes/issues/141)) ([f4f253e](https://github.com/kunchenguid/no-mistakes/commit/f4f253efdc3eeba34ad852d97f791ee7a034b060))

## [1.10.0](https://github.com/kunchenguid/no-mistakes/compare/v1.9.2...v1.10.0) (2026-04-22)


### Features

* **agent:** support agent args override ([#133](https://github.com/kunchenguid/no-mistakes/issues/133)) ([18c58ae](https://github.com/kunchenguid/no-mistakes/commit/18c58aef526a7c2b887246e80c9455bbebe27811))
* **tui:** add finding overrides for manual fix rounds ([#135](https://github.com/kunchenguid/no-mistakes/issues/135)) ([4b62714](https://github.com/kunchenguid/no-mistakes/commit/4b62714cb55be3a09fe1acd1da1532dea39d2583))

## [1.9.2](https://github.com/kunchenguid/no-mistakes/compare/v1.9.1...v1.9.2) (2026-04-22)


### Bug Fixes

* **git:** move core.bare into worktree config ([#130](https://github.com/kunchenguid/no-mistakes/issues/130)) ([75f20a9](https://github.com/kunchenguid/no-mistakes/commit/75f20a9027732ad121244a174f44f1a312b9f9d7))

## [1.9.1](https://github.com/kunchenguid/no-mistakes/compare/v1.9.0...v1.9.1) (2026-04-21)


### Bug Fixes

* **daemon:** clean up timed-out daemon startups safely ([#128](https://github.com/kunchenguid/no-mistakes/issues/128)) ([b6a2389](https://github.com/kunchenguid/no-mistakes/commit/b6a238921439347e377ed6ed46f4716e95830b6b))
* **git:** isolate gate hooks from shared hookspath changes ([#127](https://github.com/kunchenguid/no-mistakes/issues/127)) ([a1d5bab](https://github.com/kunchenguid/no-mistakes/commit/a1d5bab0631ae443d9a83943527613b743e95e3b))

## [1.9.0](https://github.com/kunchenguid/no-mistakes/compare/v1.8.1...v1.9.0) (2026-04-21)


### Features

* **cli:** cache wizard commit subject from branch suggestions ([#117](https://github.com/kunchenguid/no-mistakes/issues/117)) ([134fadb](https://github.com/kunchenguid/no-mistakes/commit/134fadb3273e11835bcb43b6d8c8866a14d3575a))
* **wizard:** show setup progress in terminal title ([#116](https://github.com/kunchenguid/no-mistakes/issues/116)) ([4d42a7a](https://github.com/kunchenguid/no-mistakes/commit/4d42a7adabd63c888c1e970829be766897306530))


### Bug Fixes

* **daemon:** harden orphaned agent server recovery ([#121](https://github.com/kunchenguid/no-mistakes/issues/121)) ([7600bb7](https://github.com/kunchenguid/no-mistakes/commit/7600bb7de56772dd67c6e023c5deec2608d0572b))
* **daemon:** tighten detached fallback around managed service stop failures ([#115](https://github.com/kunchenguid/no-mistakes/issues/115)) ([957065a](https://github.com/kunchenguid/no-mistakes/commit/957065a3637cc0b971eadb8d651ecb95feebc76e))
* **pipeline:** harden CI autofix rerun retry guards ([#123](https://github.com/kunchenguid/no-mistakes/issues/123)) ([ac8cb83](https://github.com/kunchenguid/no-mistakes/commit/ac8cb8360e0dafb90ac1e0c9b13db041cc65d35f))
* **release:** run publish jobs after skipped validation ([#113](https://github.com/kunchenguid/no-mistakes/issues/113)) ([2fa5d24](https://github.com/kunchenguid/no-mistakes/commit/2fa5d24850aa4bd1fd3b24693554257b32a9d2e5))
* **wizard:** wait for daemon run before attach handoff ([#119](https://github.com/kunchenguid/no-mistakes/issues/119)) ([ca47098](https://github.com/kunchenguid/no-mistakes/commit/ca47098b34040a18765d95922eb3158052792f28))

## [1.8.1](https://github.com/kunchenguid/no-mistakes/compare/v1.8.0...v1.8.1) (2026-04-21)


### Bug Fixes

* **tui:** backfill rerun pipeline steps without stale placeholders ([#111](https://github.com/kunchenguid/no-mistakes/issues/111)) ([ae4ae8b](https://github.com/kunchenguid/no-mistakes/commit/ae4ae8b91cbc7c830a7ce05b5728887d56f6dc67))

## [1.8.0](https://github.com/kunchenguid/no-mistakes/compare/v1.7.0...v1.8.0) (2026-04-20)


### Features

* **cli:** keep the setup wizard visible for interactive --yes runs ([#109](https://github.com/kunchenguid/no-mistakes/issues/109)) ([dffa857](https://github.com/kunchenguid/no-mistakes/commit/dffa857b721db761c0505ca43af785f4d453f137))


### Bug Fixes

* **daemon:** update panic error status after telemetry ([#106](https://github.com/kunchenguid/no-mistakes/issues/106)) ([c188e12](https://github.com/kunchenguid/no-mistakes/commit/c188e12cf47f144de9ad02a083cccceec315a063))
* **wizard:** render branch step input and status inline ([#108](https://github.com/kunchenguid/no-mistakes/issues/108)) ([d945e2d](https://github.com/kunchenguid/no-mistakes/commit/d945e2dbd6130504a9f3e4861ca8f37ef1c0eda2))

## [1.7.0](https://github.com/kunchenguid/no-mistakes/compare/v1.6.0...v1.7.0) (2026-04-20)


### Features

* **cli:** add daemon restart command ([#102](https://github.com/kunchenguid/no-mistakes/issues/102)) ([795a42d](https://github.com/kunchenguid/no-mistakes/commit/795a42da12eb72bd1952beda902f77f79a6cc2ea))
* **cli:** add non-interactive setup wizard with --yes ([#105](https://github.com/kunchenguid/no-mistakes/issues/105)) ([99d2715](https://github.com/kunchenguid/no-mistakes/commit/99d27152f064a78864dc0fe08392d0d41f545d3f))
* **docs:** add custom hero CSS and update docs ([8d5e020](https://github.com/kunchenguid/no-mistakes/commit/8d5e0209195b67b366cf192f8330cf8dc21bfec1))
* **pipeline:** add testing details to PR summaries ([#104](https://github.com/kunchenguid/no-mistakes/issues/104)) ([7adb743](https://github.com/kunchenguid/no-mistakes/commit/7adb743b14033508a4f6f7aa42631d9a0ae6e914))

## [1.6.0](https://github.com/kunchenguid/no-mistakes/compare/v1.5.0...v1.6.0) (2026-04-18)


### Features

* **telemetry:** add CLI and pipeline telemetry tracking ([#98](https://github.com/kunchenguid/no-mistakes/issues/98)) ([234a900](https://github.com/kunchenguid/no-mistakes/commit/234a9005da13b7eede50ead93393776f55eb977f))
* **telemetry:** track wizard and tui pageviews ([#100](https://github.com/kunchenguid/no-mistakes/issues/100)) ([6056357](https://github.com/kunchenguid/no-mistakes/commit/605635782508f6ce5764c09d6c0d6f3eb215f936))

## [1.5.0](https://github.com/kunchenguid/no-mistakes/compare/v1.4.0...v1.5.0) (2026-04-17)


### Features

* **pipeline:** track round history across fix cycles ([#94](https://github.com/kunchenguid/no-mistakes/issues/94)) ([9596176](https://github.com/kunchenguid/no-mistakes/commit/9596176c4943665e9ecf4abf3b605b3c198c1634))
* **wizard:** add branch-aware setup flow for run startup ([#96](https://github.com/kunchenguid/no-mistakes/issues/96)) ([da3daf4](https://github.com/kunchenguid/no-mistakes/commit/da3daf4a0dd964417986e507ee3fe6dd6d54b6fd))


### Bug Fixes

* **agent:** harden rovodev SSE parsing and server health checks ([#93](https://github.com/kunchenguid/no-mistakes/issues/93)) ([e7e377f](https://github.com/kunchenguid/no-mistakes/commit/e7e377ff347c63c801b4143e6d28af3955f68bf9))
* **pipeline:** generate MP4 demos and gate review fixes ([#91](https://github.com/kunchenguid/no-mistakes/issues/91)) ([87b6801](https://github.com/kunchenguid/no-mistakes/commit/87b68013ba7ad050574804249be7d6602e399ddb))

## [1.4.0](https://github.com/kunchenguid/no-mistakes/compare/v1.3.0...v1.4.0) (2026-04-16)


### Features

* **bitbucket:** add Bitbucket Cloud PR and CI support ([#85](https://github.com/kunchenguid/no-mistakes/issues/85)) ([800f0e9](https://github.com/kunchenguid/no-mistakes/commit/800f0e9a4db73deb46cf6bca3aa2858c59552ee1))


### Bug Fixes

* **pipeline:** tighten PR title scope selection ([#87](https://github.com/kunchenguid/no-mistakes/issues/87)) ([08bb185](https://github.com/kunchenguid/no-mistakes/commit/08bb1857b6d1843e4625452c390cc70a6dc7bbd4))

## [1.3.0](https://github.com/kunchenguid/no-mistakes/compare/v1.2.1...v1.3.0) (2026-04-16)


### Features

* **daemon:** add managed daemon service startup with fallback ([#78](https://github.com/kunchenguid/no-mistakes/issues/78)) ([c52463f](https://github.com/kunchenguid/no-mistakes/commit/c52463fe4e053fb898653e585d2c86bec38f9c5f))
* **demo:** add scripted demo pipeline workflow ([#83](https://github.com/kunchenguid/no-mistakes/issues/83)) ([af25153](https://github.com/kunchenguid/no-mistakes/commit/af25153229303fa782c480b8ba016ac8b6d1d6b1))


### Bug Fixes

* **daemon:** ensure service manager is bypassed during go test ([#82](https://github.com/kunchenguid/no-mistakes/issues/82)) ([fef7527](https://github.com/kunchenguid/no-mistakes/commit/fef752776b93c8cc59f584eac22edf4a001396ce))
* **daemon:** scope managed service names by NM_HOME ([#84](https://github.com/kunchenguid/no-mistakes/issues/84)) ([65375dc](https://github.com/kunchenguid/no-mistakes/commit/65375dc3ff98f7ed61f17358df5cb19d1c555e37))
* **review:** add note to avoid running tests during review ([#81](https://github.com/kunchenguid/no-mistakes/issues/81)) ([594db31](https://github.com/kunchenguid/no-mistakes/commit/594db3189c45c6882a3a13fedc1de2ce7a6589a0))

## [1.2.1](https://github.com/kunchenguid/no-mistakes/compare/v1.2.0...v1.2.1) (2026-04-15)


### Bug Fixes

* **prompts:** ensure documentation prompts are updated ([#74](https://github.com/kunchenguid/no-mistakes/issues/74)) ([37f5e76](https://github.com/kunchenguid/no-mistakes/commit/37f5e76510c0776a999847564f842180b8e77c72))
* **update:** guard daemon restarts by executable path ([#76](https://github.com/kunchenguid/no-mistakes/issues/76)) ([8d2782d](https://github.com/kunchenguid/no-mistakes/commit/8d2782ddbef6ff5820b4a5e9ed06b2f0eb2773af))

## [1.2.0](https://github.com/kunchenguid/no-mistakes/compare/v1.1.1...v1.2.0) (2026-04-15)


### Features

* **tui:** add rerun action for completed pipeline runs ([#71](https://github.com/kunchenguid/no-mistakes/issues/71)) ([0759e07](https://github.com/kunchenguid/no-mistakes/commit/0759e077a03b71de8f79a87fe85858ce949ac0f9))
* **tui:** show cached update indicator in footer ([#72](https://github.com/kunchenguid/no-mistakes/issues/72)) ([09f0e0d](https://github.com/kunchenguid/no-mistakes/commit/09f0e0d8b2d0e1e82fe07b759f670b9e5f1f0d10))


### Bug Fixes

* **ci:** handle merge conflicts in babysit and harden mergeability checks ([#69](https://github.com/kunchenguid/no-mistakes/issues/69)) ([9e86144](https://github.com/kunchenguid/no-mistakes/commit/9e861448314cc4ccddd259e5acd1f1bd03ec73ba))
* **pipeline:** rename follow-up fix rounds to auto-fix ([#73](https://github.com/kunchenguid/no-mistakes/issues/73)) ([23e92a8](https://github.com/kunchenguid/no-mistakes/commit/23e92a826ea635c2614ab497ca729f500323b210))
* **tui:** use available height for stacked log tail ([#68](https://github.com/kunchenguid/no-mistakes/issues/68)) ([4a5a99a](https://github.com/kunchenguid/no-mistakes/commit/4a5a99ab9484eba0091c17294891138e8d89ff6a))
* updater self-update and install.sh for user-owned paths on macOS ([#66](https://github.com/kunchenguid/no-mistakes/issues/66)) ([119665e](https://github.com/kunchenguid/no-mistakes/commit/119665e8843ffb0360feea9ef74f59f803a5a34c))
* **update:** reset daemon after self-update and document failure handling ([#70](https://github.com/kunchenguid/no-mistakes/issues/70)) ([c1001d8](https://github.com/kunchenguid/no-mistakes/commit/c1001d8da5e12e5c51069b84752b4cf298617fde))

## [1.1.1](https://github.com/kunchenguid/no-mistakes/compare/v1.1.0...v1.1.1) (2026-04-15)


### Bug Fixes

* **config:** disable auto-fix review by default ([#63](https://github.com/kunchenguid/no-mistakes/issues/63)) ([c7a55df](https://github.com/kunchenguid/no-mistakes/commit/c7a55dfcb2ce6f334596f59721176d88d7eddd0f))

## [1.1.0](https://github.com/kunchenguid/no-mistakes/compare/v1.0.0...v1.1.0) (2026-04-14)


### Features

* add risk assessment, simplify icons, dedupe box rendering ([#7](https://github.com/kunchenguid/no-mistakes/issues/7)) ([cec663c](https://github.com/kunchenguid/no-mistakes/commit/cec663c27d2c1aff7500b313657ba93c51fb5698))
* Add Windows support for daemon IPC ([#4](https://github.com/kunchenguid/no-mistakes/issues/4)) ([53b06e6](https://github.com/kunchenguid/no-mistakes/commit/53b06e6e3b220f2fffb5268c18fc68bec7abdd16))
* **cli:** add styled output for interactive and non-interactive commands ([#17](https://github.com/kunchenguid/no-mistakes/issues/17)) ([06fb84b](https://github.com/kunchenguid/no-mistakes/commit/06fb84b8801384ded0754b9b522d916091798817))
* **config:** add auto agent detection and diagnostics ([#53](https://github.com/kunchenguid/no-mistakes/issues/53)) ([4d64ffe](https://github.com/kunchenguid/no-mistakes/commit/4d64ffec3a0ec701673c25aa0d343616e8dd9e9e))
* **db:** prefer active run for the current branch ([#21](https://github.com/kunchenguid/no-mistakes/issues/21)) ([940fd91](https://github.com/kunchenguid/no-mistakes/commit/940fd91d36ecae10d8904690cf7f644cd036fdec))
* **document:** add document pipeline step and tighten autofix review handling ([#35](https://github.com/kunchenguid/no-mistakes/issues/35)) ([61f5319](https://github.com/kunchenguid/no-mistakes/commit/61f53194a3e9b335847bef0cc6ebb1c9e0dd47b3))
* generate default global config on first daemon start ([#11](https://github.com/kunchenguid/no-mistakes/issues/11)) ([a00aedd](https://github.com/kunchenguid/no-mistakes/commit/a00aeddd4f02ecb76a3da144b6028333a13240d8))
* **pipeline:** add PR summary step and harden findings reporting ([#24](https://github.com/kunchenguid/no-mistakes/issues/24)) ([cc78cbf](https://github.com/kunchenguid/no-mistakes/commit/cc78cbfdc44ea0da1bdcfef0e69e0bbf5f29fc40))
* **pipeline:** persist and sanitize dismissed findings across review cycles ([#27](https://github.com/kunchenguid/no-mistakes/issues/27)) ([92de430](https://github.com/kunchenguid/no-mistakes/commit/92de4302ee0fed0a4ca8ea91f95e72bc5e0f15bf))
* **pipeline:** skip remaining steps on empty diff ([#50](https://github.com/kunchenguid/no-mistakes/issues/50)) ([4d74bc2](https://github.com/kunchenguid/no-mistakes/commit/4d74bc22ff8cf85f18806b10c4943c74d7cf511c))
* **pr-url:** add PR URL handling to events and UI ([#20](https://github.com/kunchenguid/no-mistakes/issues/20)) ([bded084](https://github.com/kunchenguid/no-mistakes/commit/bded084dd3047fd86ee13816b335e01e5553755b))
* **prsummary:** improve generated PR description output ([#57](https://github.com/kunchenguid/no-mistakes/issues/57)) ([bb4f0bc](https://github.com/kunchenguid/no-mistakes/commit/bb4f0bc3e285163e428d3bacf94aa7ac4a7be1f2))
* **rebase:** add scoped auto-fix support for rebase conflicts ([#30](https://github.com/kunchenguid/no-mistakes/issues/30)) ([13d379b](https://github.com/kunchenguid/no-mistakes/commit/13d379b30cf8444c7d85b40474a502e50fa5280c))
* **rebase:** agent-assisted conflict resolution and execution-only step duration ([#16](https://github.com/kunchenguid/no-mistakes/issues/16)) ([3ef3d01](https://github.com/kunchenguid/no-mistakes/commit/3ef3d01c0051ecabdff0dea3b75f9fc7514ded75))
* **review:** add configurable auto-fix retries and manual babysit fixes ([#15](https://github.com/kunchenguid/no-mistakes/issues/15)) ([3d71a89](https://github.com/kunchenguid/no-mistakes/commit/3d71a89d5fe5926029e43383708b1072bcf6efd2))
* **tui:** add open PR action ([#29](https://github.com/kunchenguid/no-mistakes/issues/29)) ([ae581c8](https://github.com/kunchenguid/no-mistakes/commit/ae581c8ee60cea36d2bd9fde519c94234bc03cf6))
* **tui:** manage terminal titles across run lifecycle ([#23](https://github.com/kunchenguid/no-mistakes/issues/23)) ([c5957d5](https://github.com/kunchenguid/no-mistakes/commit/c5957d566fceff074170c83e9a8c76e28b0a8364))


### Bug Fixes

* Add configurable grace period before exiting on empty CI checks ([#8](https://github.com/kunchenguid/no-mistakes/issues/8)) ([7908189](https://github.com/kunchenguid/no-mistakes/commit/7908189ebcc69e48409958662665326617f98074))
* **agent:** improve log rendering and add separators ([61e44c0](https://github.com/kunchenguid/no-mistakes/commit/61e44c0afc8d809acd4e03f470f86a520f6dabaa))
* **agent:** retry when Claude returns no structured output ([#47](https://github.com/kunchenguid/no-mistakes/issues/47)) ([6a5784c](https://github.com/kunchenguid/no-mistakes/commit/6a5784c266696ec2ec9cd92fe1644db718090ca8))
* **babysit:** remove PR comment handling, keep CI-only monitoring ([#12](https://github.com/kunchenguid/no-mistakes/issues/12)) ([bc10e51](https://github.com/kunchenguid/no-mistakes/commit/bc10e51b15188fbd407088ace370a9a4c063c00c))
* **banner:** add banner line ([#38](https://github.com/kunchenguid/no-mistakes/issues/38)) ([a9740ad](https://github.com/kunchenguid/no-mistakes/commit/a9740adf20fbcbd02c5b0dbc1af2075c00759d8a))
* **ci:** improve auto-fix no-change handling and reporting ([#55](https://github.com/kunchenguid/no-mistakes/issues/55)) ([174dbeb](https://github.com/kunchenguid/no-mistakes/commit/174dbebbbfe934cf84c9ce03125a812574489222))
* **config:** enable rebase auto-fix by default ([#48](https://github.com/kunchenguid/no-mistakes/issues/48)) ([55a12c5](https://github.com/kunchenguid/no-mistakes/commit/55a12c545561dfe57aec628cfd1b6bae49e91e19))
* **document:** validate findings payloads and document auto-fix flow ([#43](https://github.com/kunchenguid/no-mistakes/issues/43)) ([0ab485e](https://github.com/kunchenguid/no-mistakes/commit/0ab485e8b4cd6aa65ca21e995699c3f681373d55))
* gate human review and make push banner ASCII-safe ([#31](https://github.com/kunchenguid/no-mistakes/issues/31)) ([64f0665](https://github.com/kunchenguid/no-mistakes/commit/64f066551a9629c44fa5f5c7c4610353aebd3296))
* **ipc:** add daemon request logging without health noise ([#58](https://github.com/kunchenguid/no-mistakes/issues/58)) ([a5d8c22](https://github.com/kunchenguid/no-mistakes/commit/a5d8c229bb0e6a1ffd483b234e95594c72d3e8af))
* **opencode:** correct text streaming for review snapshots ([#14](https://github.com/kunchenguid/no-mistakes/issues/14)) ([e9a22ed](https://github.com/kunchenguid/no-mistakes/commit/e9a22ed0779c6cae4d85179ea7da8782cc2dfb87))
* **pipeline:** add discrete log handling and tests ([#60](https://github.com/kunchenguid/no-mistakes/issues/60)) ([75cc374](https://github.com/kunchenguid/no-mistakes/commit/75cc374b9a4a1bed46fbfcee8ace027d716b543b))
* **pipeline:** honor step env for CI and PR commands ([#59](https://github.com/kunchenguid/no-mistakes/issues/59)) ([0d5e739](https://github.com/kunchenguid/no-mistakes/commit/0d5e73923e3f09ab049796b92792a87ccf5ff38f))
* **pipeline:** improve risk handling in PR summary and review ([#45](https://github.com/kunchenguid/no-mistakes/issues/45)) ([31b9079](https://github.com/kunchenguid/no-mistakes/commit/31b9079e6c7668e8c74ef53471f6350aadb52fac))
* **pipeline:** restore findings compatibility and harden review intent ([#51](https://github.com/kunchenguid/no-mistakes/issues/51)) ([1b93f60](https://github.com/kunchenguid/no-mistakes/commit/1b93f6016577f66982f82c03923685e71bb629d1))
* **pr-title:** enforce conventional commit format on PR titles ([#10](https://github.com/kunchenguid/no-mistakes/issues/10)) ([5d4c357](https://github.com/kunchenguid/no-mistakes/commit/5d4c357cf6c08e1ccbe0c91ad708e69b4a0dc937))
* **pr:** improve risk summary output and remove hardcoded repo link ([#33](https://github.com/kunchenguid/no-mistakes/issues/33)) ([b266e9a](https://github.com/kunchenguid/no-mistakes/commit/b266e9a631ef9d0746620ee926e18466e5ac1230))
* **prsummary:** link pipeline summary tagline ([#49](https://github.com/kunchenguid/no-mistakes/issues/49)) ([d8c80db](https://github.com/kunchenguid/no-mistakes/commit/d8c80dbeb9598bfa9a53d9a7e6ad6132e5d12756))
* **prsummary:** preserve risk visibility in PR summaries ([#28](https://github.com/kunchenguid/no-mistakes/issues/28)) ([b080cd8](https://github.com/kunchenguid/no-mistakes/commit/b080cd8fa39d35281d1b1e2e0a6be9f76706e722))
* **pr:** unwrap nested PR body JSON and improve summary handling ([#46](https://github.com/kunchenguid/no-mistakes/issues/46)) ([cd3cdc3](https://github.com/kunchenguid/no-mistakes/commit/cd3cdc3831a79dc69907fc51d1c4d3110e21f120))
* **rebase:** harden force-push handling ([#54](https://github.com/kunchenguid/no-mistakes/issues/54)) ([7f18853](https://github.com/kunchenguid/no-mistakes/commit/7f18853913aa0336413327e0163593e46c71abd4))
* remove doc guard ([#52](https://github.com/kunchenguid/no-mistakes/issues/52)) ([bdb902f](https://github.com/kunchenguid/no-mistakes/commit/bdb902f0a4a1e453157c936ecfa65355e3d938e7))
* **review:** harden autofix prompt guards and findings sanitization ([#41](https://github.com/kunchenguid/no-mistakes/issues/41)) ([31eacf6](https://github.com/kunchenguid/no-mistakes/commit/31eacf6b263f30aad27799594db803aca81fca51))
* **review:** remove commit subjects from the review prompt ([#56](https://github.com/kunchenguid/no-mistakes/issues/56)) ([f6d729e](https://github.com/kunchenguid/no-mistakes/commit/f6d729ed8038d88c156e0e024a155cd6dc907b7c))
* safe guard reverting ([#39](https://github.com/kunchenguid/no-mistakes/issues/39)) ([ccdf75e](https://github.com/kunchenguid/no-mistakes/commit/ccdf75ed9e5b190b76b238e7d5058adbbb50e14d))
* **test-step:** add empty findings handling in test step ([#9](https://github.com/kunchenguid/no-mistakes/issues/9)) ([2701d6f](https://github.com/kunchenguid/no-mistakes/commit/2701d6ff5240aa767cb5e25465ddf9f4d437823f))
* **tui:** clamp babysit pipeline height in stacked layout ([#19](https://github.com/kunchenguid/no-mistakes/issues/19)) ([a756d76](https://github.com/kunchenguid/no-mistakes/commit/a756d76d8b39f737ef9b049eda08445f55f69d17))
* **tui:** correct timer handling for fixing status ([#44](https://github.com/kunchenguid/no-mistakes/issues/44)) ([a59ded4](https://github.com/kunchenguid/no-mistakes/commit/a59ded45903671e9f806f12669e5cdc4ea2138ce))
* **tui:** preserve accumulated timer when step auto-fixes ([#61](https://github.com/kunchenguid/no-mistakes/issues/61)) ([b709608](https://github.com/kunchenguid/no-mistakes/commit/b709608097795fc19d9d737d701a1f7ab5f8e9d6))
* **tui:** preserve and flush review log output ([#18](https://github.com/kunchenguid/no-mistakes/issues/18)) ([1bc6004](https://github.com/kunchenguid/no-mistakes/commit/1bc6004e31cba391e26b8c817bf185e866148b0a))
* **tui:** preserve help and action bar space with responsive logs ([#13](https://github.com/kunchenguid/no-mistakes/issues/13)) ([3e9fb8c](https://github.com/kunchenguid/no-mistakes/commit/3e9fb8cc8a352bea3aa7177dadc6d3a0fa27fde2))
* **tui:** show findings navigation hint for multiple findings ([#62](https://github.com/kunchenguid/no-mistakes/issues/62)) ([8c65d6b](https://github.com/kunchenguid/no-mistakes/commit/8c65d6b928653550e2f06f38f8a62c312031072b))
* **tui:** stabilize babysit panel layout and status context ([#22](https://github.com/kunchenguid/no-mistakes/issues/22)) ([7a1df93](https://github.com/kunchenguid/no-mistakes/commit/7a1df93dcb25cc6aefa46186e3f57a1c54429533))
* **tui:** update terminal title formatting and tests ([#25](https://github.com/kunchenguid/no-mistakes/issues/25)) ([137a27b](https://github.com/kunchenguid/no-mistakes/commit/137a27ba7c447b39d10e9fa61a7b6fa8800f1395))

## 1.0.0 (2026-04-11)


### Features

* e2e implementation ([e7e6bef](https://github.com/kunchenguid/no-mistakes/commit/e7e6bef67f5e5ffa39bcfdb76998cf409e06fe90))
* initial implementation ([3ff337b](https://github.com/kunchenguid/no-mistakes/commit/3ff337b76664dc7fc090eabff8fec937dbfd0d3b))
* **makefile:** add daemon start/stop to install ([818ad06](https://github.com/kunchenguid/no-mistakes/commit/818ad062ae50f305055903ffbd36bb75fbc52df8))
* **pipeline:** add cancel run support ([ea5056f](https://github.com/kunchenguid/no-mistakes/commit/ea5056f261cb8f1765307a7f88dcf810023ced9e))
* **pipeline:** add rebase step and fetch default branch ([a599581](https://github.com/kunchenguid/no-mistakes/commit/a599581788dcdb8f08bd52076a213f3a7594f5a7))
* **pipeline:** use branch base SHA for diffs ([51473e9](https://github.com/kunchenguid/no-mistakes/commit/51473e9dab77eb34ce1d9464f6bedf5646e85fd7))
* **tui:** add responsive layout for wide terminals ([dd0120c](https://github.com/kunchenguid/no-mistakes/commit/dd0120c6fbad3aba38a705c73c36b7e90469645d))
* **tui:** improve pipeline header and help overlay layout ([3643ab0](https://github.com/kunchenguid/no-mistakes/commit/3643ab04fcbdd7bf30da5ae116f07630668434f6))


### Bug Fixes

* Fix push step and harden pipeline commit handling ([#3](https://github.com/kunchenguid/no-mistakes/issues/3)) ([97330c4](https://github.com/kunchenguid/no-mistakes/commit/97330c4678da1c7ca02df40b81713abb6153b190))
