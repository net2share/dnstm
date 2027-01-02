# Changelog

## [0.9.5](https://github.com/net2share/dnstm/compare/v0.9.4...v0.9.5) (2027-01-02)


### Features

* several domains for one VayDNS tunnel ([#266](https://github.com/net2share/dnstm/issues/266)) ([f080786](https://github.com/net2share/dnstm/commit/f080786cc8052a47df79f857ac3db34c5b0ff60a))
* show each tunnel only its own files ([#253](https://github.com/net2share/dnstm/issues/253)) ([4d6d624](https://github.com/net2share/dnstm/commit/4d6d624419294385aa997e23c9ffdbf2a40cf016))
* use VayDNS v0.4.3 ([#265](https://github.com/net2share/dnstm/issues/265)) ([82f5022](https://github.com/net2share/dnstm/commit/82f502294c8b44a95cf52841428a2c4b96e800c7))


### Bug Fixes

* let the services into /etc/dnstm also with a strict umask ([#262](https://github.com/net2share/dnstm/issues/262)) ([0d287cb](https://github.com/net2share/dnstm/commit/0d287cb35496ab0003e7650916815d556fde1522))
* **update:** replace no tunnel program while the config cannot be read ([#263](https://github.com/net2share/dnstm/issues/263)) ([566c393](https://github.com/net2share/dnstm/commit/566c393236e2af2ac784be3bf39261fa076a9a90))
* **update:** try tunnels again that systemd has given up on, and leave stopped ones alone ([#264](https://github.com/net2share/dnstm/issues/264)) ([056822b](https://github.com/net2share/dnstm/commit/056822b60946656d3bc2955302e038ab0ac01ee6))

## [0.9.4](https://github.com/net2share/dnstm/compare/v0.9.3...v0.9.4) (2027-01-02)


### Features

* advise against two tunnels below one registered domain ([#256](https://github.com/net2share/dnstm/issues/256)) ([78262cd](https://github.com/net2share/dnstm/commit/78262cd853b85e971bb8ec01afa761d58800d060))
* say when a domain is too long for networks with short names ([#258](https://github.com/net2share/dnstm/issues/258)) ([402fca1](https://github.com/net2share/dnstm/commit/402fca17c22e0e56f4819ae84ddceecf3c179c7a))
* use VayDNS v0.4.2, and mark its queue settings as deprecated ([#259](https://github.com/net2share/dnstm/issues/259)) ([bfb6470](https://github.com/net2share/dnstm/commit/bfb64703e574a31203466754105496c83d198b15))


### Bug Fixes

* create a missing service of a tunnel again when it starts ([#246](https://github.com/net2share/dnstm/issues/246)) ([b01ff32](https://github.com/net2share/dnstm/commit/b01ff3245ff2382c33adaac06ce484b51e3a66fb))
* do not suggest a password on the command line ([#244](https://github.com/net2share/dnstm/issues/244)) ([dc05f41](https://github.com/net2share/dnstm/commit/dc05f41708f047a384a6a3cf02eaf332e9341477))
* go back if a tunnel does not work with an updated program ([#252](https://github.com/net2share/dnstm/issues/252)) ([9f26946](https://github.com/net2share/dnstm/commit/9f26946d7bfefe4a8d62d3425aec123291be0f36))
* keep the keys of tunnels that config load removes ([#248](https://github.com/net2share/dnstm/issues/248)) ([4750735](https://github.com/net2share/dnstm/commit/47507357cc3dc79c521c5da2cd0af331d51858f0))
* move the DNS router to the server's address when that comes late ([#250](https://github.com/net2share/dnstm/issues/250)) ([b051f43](https://github.com/net2share/dnstm/commit/b051f437bf93dc75e862a435c35ebbad725e4321))
* **reverse:** give every resolver the same limit ([#251](https://github.com/net2share/dnstm/issues/251)) ([0ed79df](https://github.com/net2share/dnstm/commit/0ed79df2ae9a6f9ce689110108e50a1338609994))
* **slipstream:** say that a domain can have at most 33 characters ([#249](https://github.com/net2share/dnstm/issues/249)) ([d166be1](https://github.com/net2share/dnstm/commit/d166be10f8ec5403d2cfa280f35c2f0734e54d34))
* stop tunnels whose service file is gone in config load and uninstall ([#247](https://github.com/net2share/dnstm/issues/247)) ([4833ba0](https://github.com/net2share/dnstm/commit/4833ba0c262dcb783297fc3f71fd446bbca01a19))
* suggest the right name for the DNS records of domains such as example.co.uk ([#245](https://github.com/net2share/dnstm/issues/245)) ([5b61dde](https://github.com/net2share/dnstm/commit/5b61dded5dcff2c25bbca02dba62970c1731d5ce))
* use sshtun-user v0.3.17 ([#242](https://github.com/net2share/dnstm/issues/242)) ([4dd7d5a](https://github.com/net2share/dnstm/commit/4dd7d5a34cabba1ab16d29454eff7a9520fe189e))

## [0.9.3](https://github.com/net2share/dnstm/compare/v0.9.2...v0.9.3) (2027-01-01)


### Features

* say how short a domain must be for networks with a limit ([#232](https://github.com/net2share/dnstm/issues/232)) ([aa2ecc6](https://github.com/net2share/dnstm/commit/aa2ecc679c6b8c0f528da8482222dc9ce89d6b37))
* use all resolvers of a reverse tunnel together ([#229](https://github.com/net2share/dnstm/issues/229)) ([1c05868](https://github.com/net2share/dnstm/commit/1c05868842b80ad8f6c4aa5e08ab09d62d26d0b0))
* use VayDNS v0.4.1 ([#235](https://github.com/net2share/dnstm/issues/235)) ([79de092](https://github.com/net2share/dnstm/commit/79de0920d6dfea5762578a423737427a49e256b6))
* warn about a small KCP window ([#231](https://github.com/net2share/dnstm/issues/231)) ([2f66a37](https://github.com/net2share/dnstm/commit/2f66a371eb19195f607c506cebc238e426bc5904))


### Bug Fixes

* call the menu entry SSH Tunnel Users, and correct some messages ([#240](https://github.com/net2share/dnstm/issues/240)) ([2673cc3](https://github.com/net2share/dnstm/commit/2673cc3809db46abdd99b4fe34797346c652a193))
* name the menu as the first step after an install ([#238](https://github.com/net2share/dnstm/issues/238)) ([2178485](https://github.com/net2share/dnstm/commit/2178485ed681646479fd30a57532e3e94ea24eb8))
* **reverse:** keep new streams when a tunnel comes back ([#236](https://github.com/net2share/dnstm/issues/236)) ([e2e347a](https://github.com/net2share/dnstm/commit/e2e347a8353e817103528b6c96aaff7514c25c6a))
* **router:** let VayDNS tell resolvers apart ([#228](https://github.com/net2share/dnstm/issues/228)) ([b147f88](https://github.com/net2share/dnstm/commit/b147f88bc621403ef0f5710576d35b29825c6571))

## [0.9.2](https://github.com/net2share/dnstm/compare/v0.9.1...v0.9.2) (2026-12-31)


### Features

* suggest an SSH key for root when a tunnel to SSH is added ([#223](https://github.com/net2share/dnstm/issues/223)) ([105c0fe](https://github.com/net2share/dnstm/commit/105c0fe22544646f7a72bd21b7f9c31f4714d942))


### Bug Fixes

* say when a reverse tunnel helps, and when a direct one is better ([#225](https://github.com/net2share/dnstm/issues/225)) ([038d71c](https://github.com/net2share/dnstm/commit/038d71c46b202c700f8f3c2fce35923e4228cabb))
* start on the recommended backend, and offer no Remove for that of a reverse tunnel ([#217](https://github.com/net2share/dnstm/issues/217)) ([1b05186](https://github.com/net2share/dnstm/commit/1b05186a308a109f68aef75a624ea79aa9d4eaa7))
* use go-corelib v0.1.21 ([#227](https://github.com/net2share/dnstm/issues/227)) ([d1f21cb](https://github.com/net2share/dnstm/commit/d1f21cba7eb3d4e2b4f5484dab4135d4146cd819))
* warn on the command line when the login of the SOCKS proxy is turned off ([#222](https://github.com/net2share/dnstm/issues/222)) ([ca6ac0c](https://github.com/net2share/dnstm/commit/ca6ac0c6910d092ad87953d46cab493b11ea0c6b))

## [0.9.1](https://github.com/net2share/dnstm/compare/v0.9.0...v0.9.1) (2026-12-30)


### Bug Fixes

* clearer questions and messages in the menu ([#215](https://github.com/net2share/dnstm/issues/215)) ([9a166b2](https://github.com/net2share/dnstm/commit/9a166b2e75a461e711b842bc02b5323030793b54))
* do not expect a crashing tunnel to run after a roll-back ([#208](https://github.com/net2share/dnstm/issues/208)) ([0549083](https://github.com/net2share/dnstm/commit/0549083960e8d649897394a015d685b28886df2c))
* keep tunnel units that are links ([#207](https://github.com/net2share/dnstm/issues/207)) ([96aca30](https://github.com/net2share/dnstm/commit/96aca307473df0f53078d28ac22d183ee3644d66))
* **router:** refuse queries for a tunnel that is down ([#206](https://github.com/net2share/dnstm/issues/206)) ([b6dd5ad](https://github.com/net2share/dnstm/commit/b6dd5adbf0d9a26772b2ab5bd3c6d0b70efae14b))
* say before the switch that two tunnels share a domain ([#213](https://github.com/net2share/dnstm/issues/213)) ([b73400d](https://github.com/net2share/dnstm/commit/b73400d301ab774d8f0c8d47e388b1c396d92df0))
* say if a domain is too long for dnstt-client ([#212](https://github.com/net2share/dnstm/issues/212)) ([261fa14](https://github.com/net2share/dnstm/commit/261fa14dea65e1bed3db446c8c9b05ecb6328a64))
* say what keeps tunnels and the SOCKS proxy from running ([#209](https://github.com/net2share/dnstm/issues/209)) ([4d938e5](https://github.com/net2share/dnstm/commit/4d938e5827c098cc9ca7291026008b8d0e6a2e98))
* use sshtun-user v0.3.16 ([#216](https://github.com/net2share/dnstm/issues/216)) ([e43d7c5](https://github.com/net2share/dnstm/commit/e43d7c5b7f9ce8d85c71d8816374fe2b2d37f5d5))
* warn in router logs if the config cannot be read ([#210](https://github.com/net2share/dnstm/issues/210)) ([b74cf2b](https://github.com/net2share/dnstm/commit/b74cf2bad85b3fe98816f5d8cd82aeb9d0d3132e))

## [0.9.0](https://github.com/net2share/dnstm/compare/v0.8.2...v0.9.0) (2026-12-30)


### ⚠ BREAKING CHANGES

* **vaydns:** tunnels with the record types a and aaaa need vaydns-client v0.3.0 or later, and a tunnel of type a needs an MTU of at least 730.

### Features

* add reverse tunnels ([#200](https://github.com/net2share/dnstm/issues/200)) ([3208830](https://github.com/net2share/dnstm/commit/3208830aa59ac208e17026eaa7c211d6a99aeb00))
* **router:** refuse queries for unknown domains ([#203](https://github.com/net2share/dnstm/issues/203)) ([0550556](https://github.com/net2share/dnstm/commit/0550556b0ee4ff9bedd17fbdd4ff498b2ce87617))
* update VayDNS to v0.4.0 ([#205](https://github.com/net2share/dnstm/issues/205)) ([9d9ea66](https://github.com/net2share/dnstm/commit/9d9ea669e4af78a7093762c4a62091e8ea60500e))
* **vaydns:** use VayDNS v0.3.0 ([#195](https://github.com/net2share/dnstm/issues/195)) ([db53892](https://github.com/net2share/dnstm/commit/db5389293fc6b131ab76c6b4fae441a39b34d7d8))


### Bug Fixes

* **router:** do not lose answers when many clients download ([#201](https://github.com/net2share/dnstm/issues/201)) ([755eb15](https://github.com/net2share/dnstm/commit/755eb1584aa3387adc0492f44fb33a85e230bc1a))
* **router:** let resolvers remember that a name has no records ([#204](https://github.com/net2share/dnstm/issues/204)) ([ca125f1](https://github.com/net2share/dnstm/commit/ca125f1243d1d1afc257a44fc395570c8ed82a05))
* **router:** limit the TCP connections to tunnels ([#202](https://github.com/net2share/dnstm/issues/202)) ([7230861](https://github.com/net2share/dnstm/commit/72308612e0bd6c02de6f4df3dfac385c20f17eee))
* start the SOCKS proxy and DNS router that a tunnel needs ([#198](https://github.com/net2share/dnstm/issues/198)) ([e02384c](https://github.com/net2share/dnstm/commit/e02384c0bc106ad05701f932cf8adefe228f850e))
* use sshtun-user v0.3.14 ([#197](https://github.com/net2share/dnstm/issues/197)) ([db8c35d](https://github.com/net2share/dnstm/commit/db8c35d545bd902a7c9d8a9c17cf89ba8101670d))
* use sshtun-user v0.3.15 ([#199](https://github.com/net2share/dnstm/issues/199)) ([379fdf2](https://github.com/net2share/dnstm/commit/379fdf22a148816bd76a0327e04edfe8285fedec))

## [0.8.2](https://github.com/net2share/dnstm/compare/v0.8.1...v0.8.2) (2026-12-29)


### Features

* answer DNS queries over TCP ([#176](https://github.com/net2share/dnstm/issues/176)) ([fbb2800](https://github.com/net2share/dnstm/commit/fbb28003091d1536db1c7054cbb40cc7dd583e31))


### Bug Fixes

* ask in the menu before stopping the router ([#188](https://github.com/net2share/dnstm/issues/188)) ([8a24168](https://github.com/net2share/dnstm/commit/8a24168f12a20061f35b42b4b54c3dc5c85b41dc))
* ask in the menu before switching modes or turning off the login ([#180](https://github.com/net2share/dnstm/issues/180)) ([be030e0](https://github.com/net2share/dnstm/commit/be030e079f877ffe44ca9a4cb4ea0ecae5cadb02))
* call a tunnel that keeps crashing "Failing", not "Stopped" ([#190](https://github.com/net2share/dnstm/issues/190)) ([90a1c09](https://github.com/net2share/dnstm/commit/90a1c09be16dc721a0dea8910755210113c8d233))
* check each answer in the menu's forms and keep what was typed ([#183](https://github.com/net2share/dnstm/issues/183)) ([38b6334](https://github.com/net2share/dnstm/commit/38b63343f80ba48033e7de30dd822fa7c46ee73a))
* do not report a tunnel that keeps crashing as started ([#185](https://github.com/net2share/dnstm/issues/185)) ([bd22bbf](https://github.com/net2share/dnstm/commit/bd22bbfb6a544832801cccfab7b2d07e9daa8ff0))
* keep your place in the menu and activate a tunnel from its page ([#186](https://github.com/net2share/dnstm/issues/186)) ([c8d2448](https://github.com/net2share/dnstm/commit/c8d2448d47694a7047e1c38e39f2f4b413ef9d6e))
* let the menu finish an unfinished install ([#182](https://github.com/net2share/dnstm/issues/182)) ([1c815af](https://github.com/net2share/dnstm/commit/1c815af224021f99faa6bb5c822b0a40151700d2))
* name menu entries instead of commands in the menu ([#193](https://github.com/net2share/dnstm/issues/193)) ([76a793e](https://github.com/net2share/dnstm/commit/76a793e586336c59afd126169a8e57bf84a7de10))
* say in the menu what an update restarts and what failed ([#184](https://github.com/net2share/dnstm/issues/184)) ([16e3977](https://github.com/net2share/dnstm/commit/16e397790fb658e5f72c2746128f8e8e470fa1eb))
* say what removing a tunnel and uninstalling delete ([#192](https://github.com/net2share/dnstm/issues/192)) ([16ba25e](https://github.com/net2share/dnstm/commit/16ba25e5fb8d6d55b824863e286a0399c35aa5a9))
* show progress while the menu changes the SOCKS login ([#187](https://github.com/net2share/dnstm/issues/187)) ([6101aa0](https://github.com/net2share/dnstm/commit/6101aa0fab3047010005bc58b7cb3966d4d971bc))
* show the active tunnel's log as the router's in single mode ([#191](https://github.com/net2share/dnstm/issues/191)) ([41ff42c](https://github.com/net2share/dnstm/commit/41ff42c6b1890e2932035bd55526dc77b0a509e8))
* show the whole share URL in the menu ([#181](https://github.com/net2share/dnstm/issues/181)) ([2cb985f](https://github.com/net2share/dnstm/commit/2cb985f9474903478bb514a5aac47971946e9664))
* start a stopped SOCKS proxy and show when it is down ([#189](https://github.com/net2share/dnstm/issues/189)) ([8a8fe54](https://github.com/net2share/dnstm/commit/8a8fe54c7d46f662ab48fe3b60d5d538be35533a))
* use sshtun-user v0.3.13 and fit the menu on small terminals ([#194](https://github.com/net2share/dnstm/issues/194)) ([21f7131](https://github.com/net2share/dnstm/commit/21f7131bbce790368b68ef3d0393c0f45a921f33))
* **vaydns:** refuse settings with which vaydns-server does not start ([#178](https://github.com/net2share/dnstm/issues/178)) ([463a5da](https://github.com/net2share/dnstm/commit/463a5dad6d8050484df1c9f38ee8eea3431c8f01))

## [0.8.1](https://github.com/net2share/dnstm/compare/v0.8.0...v0.8.1) (2026-12-25)


### Features

* **vaydns:** give new tunnels 4-byte client IDs ([#173](https://github.com/net2share/dnstm/issues/173)) ([2cffa62](https://github.com/net2share/dnstm/commit/2cffa620036a6b2cd662a8f0baf874b593db81e2))


### Bug Fixes

* keep failed logins of one SSH tunnel user from locking out the others ([#170](https://github.com/net2share/dnstm/issues/170)) ([9f14aa3](https://github.com/net2share/dnstm/commit/9f14aa3073e31e2a1ea760c202d3c03d90c56de3))
* keep the sites SSH tunnel users visit out of the log ([#174](https://github.com/net2share/dnstm/issues/174)) ([c866c99](https://github.com/net2share/dnstm/commit/c866c99ed20052729eab5f665ab54e20c0ec52a6))
* open port 53 for UDP only ([#171](https://github.com/net2share/dnstm/issues/171)) ([f5b0338](https://github.com/net2share/dnstm/commit/f5b0338d3a0da200d48317817fc3a51bb8db013a))
* run Slipstream on Debian 10, Ubuntu 20.04 and other older systems ([#168](https://github.com/net2share/dnstm/issues/168)) ([5ab3466](https://github.com/net2share/dnstm/commit/5ab3466cc8c0538d36a9774e3bbd08b0e712de63))
* **shadowsocks:** keep the sites clients visit out of the logs ([#172](https://github.com/net2share/dnstm/issues/172)) ([c8fd7c8](https://github.com/net2share/dnstm/commit/c8fd7c86848c0a022fd845b4adc34eaaa19e05ba))
* **shadowsocks:** run tunnels with block_private only while the SOCKS proxy does ([#162](https://github.com/net2share/dnstm/issues/162)) ([cb3db61](https://github.com/net2share/dnstm/commit/cb3db61a503dfc9a1b7d61dc071e8dab69ac5913))
* **vaydns:** use VayDNS v0.2.9 ([#175](https://github.com/net2share/dnstm/issues/175)) ([9b31325](https://github.com/net2share/dnstm/commit/9b31325e917e413738fca821a49660d15cad6efd))

## [0.8.0](https://github.com/net2share/dnstm/compare/v0.7.1...v0.8.0) (2026-12-23)


### ⚠ BREAKING CHANGES

* refuse options and values that have no effect ([#158](https://github.com/net2share/dnstm/issues/158))
* **share:** clients must read the dnst-url-spec format (net2share/dnstc#12)

### Features

* **binary:** check Shadowsocks downloads against built-in hashes ([#159](https://github.com/net2share/dnstm/issues/159)) ([7d8de9a](https://github.com/net2share/dnstm/commit/7d8de9a7c02f8564d911a0b86b37517f0615382c))
* **install:** add --redownload to replace broken binaries ([#160](https://github.com/net2share/dnstm/issues/160)) ([c4d0f96](https://github.com/net2share/dnstm/commit/c4d0f9672488a2df7d05aff51c646186e0884947))
* keep updates within the major version ([#145](https://github.com/net2share/dnstm/issues/145)) ([d078ac0](https://github.com/net2share/dnstm/commit/d078ac0f41c932a603a69eb3e2a1468aadcfca55))
* refuse options and values that have no effect ([#158](https://github.com/net2share/dnstm/issues/158)) ([feef8a3](https://github.com/net2share/dnstm/commit/feef8a368e575b1d3656566a64e17074cb289842))
* **shadowsocks:** keep clients of new backends off the server's private addresses ([#156](https://github.com/net2share/dnstm/issues/156)) ([ab869b5](https://github.com/net2share/dnstm/commit/ab869b5d2eb79cfc32cce6b0d41ff37d7745856a))
* **share:** emit dnst:// URLs per dnst-url-spec v1.0 ([#114](https://github.com/net2share/dnstm/issues/114)) ([74350e5](https://github.com/net2share/dnstm/commit/74350e54bc05426b3362ffe90ee001d3d6b982f3))
* **socks:** replace microsocks with a built-in SOCKS5 proxy ([#97](https://github.com/net2share/dnstm/issues/97)) ([f519070](https://github.com/net2share/dnstm/commit/f5190709ba145b63a81454e701671cac502e0852))
* **tui:** ask for VayDNS advanced options on request when adding a tunnel ([#141](https://github.com/net2share/dnstm/issues/141)) ([0800059](https://github.com/net2share/dnstm/commit/08000593214f7d32c2d6791d8458f9a23b0673be))


### Bug Fixes

* **backend:** only the socks and ssh backends are built in, not every backend of their types ([#123](https://github.com/net2share/dnstm/issues/123)) ([31ca51f](https://github.com/net2share/dnstm/commit/31ca51f747475c7162c1fe6444873ef9e9a64ad0))
* **binary:** pin dnstt to v1.20260501.0 with checksums ([#116](https://github.com/net2share/dnstm/issues/116)) ([cabef64](https://github.com/net2share/dnstm/commit/cabef64eb26a842160355abff72c80d44f148641))
* **build:** add CGO_ENABLED=0 for static binaries ([9e1ec7f](https://github.com/net2share/dnstm/commit/9e1ec7fe972ff96362930e50667d19a40041c9c2))
* **cli:** accept true/false after a boolean flag; reject unknown help topics ([#119](https://github.com/net2share/dnstm/issues/119)) ([3727c3d](https://github.com/net2share/dnstm/commit/3727c3d0733888055e85559ec9bc3ac3a609df66))
* **cli:** keep the mode on reinstall, compare domains ignoring case, quieter errors ([#100](https://github.com/net2share/dnstm/issues/100)) ([00fccd4](https://github.com/net2share/dnstm/commit/00fccd48cdafb1b79062f5621fe5796f867e0a8b))
* **cli:** match -t and --backend tags ignoring case ([#134](https://github.com/net2share/dnstm/issues/134)) ([d4738d6](https://github.com/net2share/dnstm/commit/d4738d6a0ef8f0a0cf22008472d11c2ee0bf2df2))
* **cli:** reject unknown subcommands and unexpected arguments ([#112](https://github.com/net2share/dnstm/issues/112)) ([68afbd8](https://github.com/net2share/dnstm/commit/68afbd827ba7d014149da554af8bd51927f02dad))
* **cli:** run read-only and teardown commands when a transport binary is missing ([#128](https://github.com/net2share/dnstm/issues/128)) ([0dc42c3](https://github.com/net2share/dnstm/commit/0dc42c3ecf61130d84e5eced5cb737119ba8b90e))
* **config:** preserve tunnel keys and roll back failed config load ([#90](https://github.com/net2share/dnstm/issues/90)) ([7080aa1](https://github.com/net2share/dnstm/commit/7080aa18678b7761cbbc9d77eb66728699bef68c))
* **config:** validate every config write and tunnel add up front ([#92](https://github.com/net2share/dnstm/issues/92)) ([98baefb](https://github.com/net2share/dnstm/commit/98baefbc6136e37de11ad3b53e11dee11fb0b0d0))
* **config:** warn about unknown keys and reject key files services cannot read ([#108](https://github.com/net2share/dnstm/issues/108)) ([c507bd2](https://github.com/net2share/dnstm/commit/c507bd2213273c5107a8eb5ed693de636b0b1670))
* **deps:** bump golang.org/x/crypto to v0.62.0 ([#101](https://github.com/net2share/dnstm/issues/101)) ([f732b77](https://github.com/net2share/dnstm/commit/f732b771a5c2e2f9bd813a0ccd4b764fe2a18aae))
* **deps:** bump vaydns to v0.2.8, slipstream to v2026.04.22.1 and shadowsocks-rust to v1.25.0 ([#99](https://github.com/net2share/dnstm/issues/99)) ([bccfb4f](https://github.com/net2share/dnstm/commit/bccfb4f29cd82722ffd80ea3d18aca74e5a097d5))
* **dnsrouter:** bound per-query state and route by longest suffix ([#94](https://github.com/net2share/dnstm/issues/94)) ([54ee5d7](https://github.com/net2share/dnstm/commit/54ee5d7c8662537c8f0152f2aeb69f2abfb11e71))
* finish a change when the session drops, and write files in one step ([#150](https://github.com/net2share/dnstm/issues/150)) ([fc0d525](https://github.com/net2share/dnstm/commit/fc0d52576c58950a5e1ffdddecbed9705c44e917))
* **install:** finish an install that was never set up ([#147](https://github.com/net2share/dnstm/issues/147)) ([a8ca365](https://github.com/net2share/dnstm/commit/a8ca36514e8eb3b718938722da8fa73583065797))
* **install:** finish failed installs and record only what is on disk ([#110](https://github.com/net2share/dnstm/issues/110)) ([78d6df2](https://github.com/net2share/dnstm/commit/78d6df2e24e9095350629c537ad98d8d62ff1a72))
* **install:** warn when the SOCKS proxy does not stay running ([#151](https://github.com/net2share/dnstm/issues/151)) ([37741f3](https://github.com/net2share/dnstm/commit/37741f3e39cd2ffd3070f68e338d32c2837701e0))
* **keys:** keep keys other tunnels use, refuse FIFOs and mismatched cert pairs ([#117](https://github.com/net2share/dnstm/issues/117)) ([5887de8](https://github.com/net2share/dnstm/commit/5887de8ad7b51cda36e140f7fd85fca137f1f6b0))
* **menu:** scroll logs and long menus, and check answers where they are typed ([#149](https://github.com/net2share/dnstm/issues/149)) ([ce594b0](https://github.com/net2share/dnstm/commit/ce594b0db22b9985a5b8b6f567cdec18d7b44398))
* **menu:** show the full menu while a transport binary is missing ([#138](https://github.com/net2share/dnstm/issues/138)) ([357f3bb](https://github.com/net2share/dnstm/commit/357f3bb7d6a26fc6f002c13bd5d2abcfcaed86ea))
* **network:** count CGNAT addresses as private when picking the external IP ([#113](https://github.com/net2share/dnstm/issues/113)) ([4fc1fe5](https://github.com/net2share/dnstm/commit/4fc1fe57b6ac79e8369282fd12b456bce5cbf711))
* **network:** stop flushing NAT chains; enable the DNS router at boot ([#93](https://github.com/net2share/dnstm/issues/93)) ([9fee08f](https://github.com/net2share/dnstm/commit/9fee08fdbcda1a4fa918be642c01ccc3a466af9c))
* **platforms:** support 386 and armv7 where builds exist ([#98](https://github.com/net2share/dnstm/issues/98)) ([b382b4d](https://github.com/net2share/dnstm/commit/b382b4d1495a6fb0c8f123dc67b437e44c56dc58))
* replace linked tunnel files, and refuse values that cannot work ([#152](https://github.com/net2share/dnstm/issues/152)) ([2e7ace9](https://github.com/net2share/dnstm/commit/2e7ace9180430f97cbe61a61a408b3bd7be2e639))
* **router:** follow the server's address in single mode ([#153](https://github.com/net2share/dnstm/issues/153)) ([4a11a2b](https://github.com/net2share/dnstm/commit/4a11a2b4a05db6678d3dbdcec18f52b5e572fcc2))
* **router:** make switch, mode change and start transactional ([#95](https://github.com/net2share/dnstm/issues/95)) ([4e1d91c](https://github.com/net2share/dnstm/commit/4e1d91cb41b3b3199e954d7a7e0fa7628dd080ff))
* **router:** plan every unit before a mode or tunnel switch stops anything ([#132](https://github.com/net2share/dnstm/issues/132)) ([40c1d25](https://github.com/net2share/dnstm/commit/40c1d253d8171e856720fee082b8f54a0c173134))
* **router:** start, stop and list tunnels in config order ([#115](https://github.com/net2share/dnstm/issues/115)) ([a22b313](https://github.com/net2share/dnstm/commit/a22b3133e990a67b42c3fffce6641a4bfc6d65d0))
* run commands that change the server one at a time ([#139](https://github.com/net2share/dnstm/issues/139)) ([4359a7f](https://github.com/net2share/dnstm/commit/4359a7f1d96cf630101a56e8cf466a7e130fa83f))
* **service:** quote unit command lines and validate unit-bound fields ([#91](https://github.com/net2share/dnstm/issues/91)) ([44b06ef](https://github.com/net2share/dnstm/commit/44b06ef45bf1dceeaf79896ed636a05b908ae13b))
* **share:** bound the SSH credential check and tell an unreachable server from refused credentials ([#120](https://github.com/net2share/dnstm/issues/120)) ([eef9020](https://github.com/net2share/dnstm/commit/eef902080353a32c37eb9b8b736de3a7e4d29607))
* **share:** check a password and a key together when both are given ([#136](https://github.com/net2share/dnstm/issues/136)) ([114d58c](https://github.com/net2share/dnstm/commit/114d58cc0b702982e062754d6662cfd3850ed1a7))
* start the DNS router when adding or starting a tunnel in multi mode ([#143](https://github.com/net2share/dnstm/issues/143)) ([7f4724e](https://github.com/net2share/dnstm/commit/7f4724e077da0b5c0f25f4be64a0b7ebdd4b682e))
* **status:** show port 53 for the active tunnel in single mode ([#124](https://github.com/net2share/dnstm/issues/124)) ([9ba4322](https://github.com/net2share/dnstm/commit/9ba4322c8a9b47a37a564dfa92ea4c8165b90ca6))
* **system:** give the dnstm user its own group; build a unit before replacing it ([#125](https://github.com/net2share/dnstm/issues/125)) ([49a455b](https://github.com/net2share/dnstm/commit/49a455b61cb96493e4c66183d0d336e7b9002e60))
* **tui:** cancel tunnel add on esc; correct router switch hints and confirm titles ([#122](https://github.com/net2share/dnstm/issues/122)) ([1ba3b6a](https://github.com/net2share/dnstm/commit/1ba3b6adf67e44fb80f788d4a6c9571706c87a9e))
* **tui:** mask passwords and keep messages readable ([#107](https://github.com/net2share/dnstm/issues/107)) ([4bc75ca](https://github.com/net2share/dnstm/commit/4bc75ca2dc12e7999a13f4a2779118dd0ab14c6e))
* **tunnel:** hide the SOCKS password in tunnel status ([#135](https://github.com/net2share/dnstm/issues/135)) ([2e0a20e](https://github.com/net2share/dnstm/commit/2e0a20ed4b2b6f1a7e856f24631790b3f0de4644))
* **tunnel:** report a tunnel that does not stay running after start ([#118](https://github.com/net2share/dnstm/issues/118)) ([43490b4](https://github.com/net2share/dnstm/commit/43490b4dbec064530fd78254baf3d1dc09070845))
* **tunnel:** stop crash-looping tunnels and refresh routes on remove ([#105](https://github.com/net2share/dnstm/issues/105)) ([60053ce](https://github.com/net2share/dnstm/commit/60053ce2a79b3348b2acf9f80aa1ddca06072d89))
* **uninstall:** keep binaries and firewall rules dnstm did not add ([#155](https://github.com/net2share/dnstm/issues/155)) ([4976f63](https://github.com/net2share/dnstm/commit/4976f63737cbdc351cb61fcc938906ea8b873248))
* **uninstall:** remove every unit without a config and report failures ([#111](https://github.com/net2share/dnstm/issues/111)) ([02f69a0](https://github.com/net2share/dnstm/commit/02f69a05ee480e416d8e7cbf6f71028dabe56933))
* **update:** exit non-zero when the check fails and nothing else was found ([#133](https://github.com/net2share/dnstm/issues/133)) ([97220d2](https://github.com/net2share/dnstm/commit/97220d2a1703f341c2279be58aa3d50ce547f055))
* **update:** refuse --self with --binaries; report a failed check ([#121](https://github.com/net2share/dnstm/issues/121)) ([031e917](https://github.com/net2share/dnstm/commit/031e917a2e72840a3aa9bf405c0a36ca478c7f66))
* **update:** verify downloads and replace binaries in place ([#96](https://github.com/net2share/dnstm/issues/96)) ([cffb251](https://github.com/net2share/dnstm/commit/cffb251b2719a477fd49562afa4a0ca5cb36a34d))
* **upgrade:** give the dnstm user its group; make services match the mode ([#131](https://github.com/net2share/dnstm/issues/131)) ([aa817ac](https://github.com/net2share/dnstm/commit/aa817acfb25bdcc030989c9201ff9fed747cd835))
* warn when an older dnstm runs on a newer server ([#154](https://github.com/net2share/dnstm/issues/154)) ([c45ef1f](https://github.com/net2share/dnstm/commit/c45ef1fcae4b43879e254ecd71acbbac2659e15f))

## [0.7.1](https://github.com/net2share/dnstm/compare/v0.7.0...v0.7.1) (2026-04-02)


### Bug Fixes

* **vaydns:** validate record-type, show VayDNS details in CLI output ([4ab1b8d](https://github.com/net2share/dnstm/commit/4ab1b8d2f10c361b85887110548b2711370a5f7d))

## [0.7.0](https://github.com/net2share/dnstm/compare/v0.6.8...v0.7.0) (2026-04-02)


### Features

* add VayDNS transport support ([#78](https://github.com/net2share/dnstm/issues/78)) ([dcba892](https://github.com/net2share/dnstm/commit/dcba892d810d3570203638b39e94d2ecb8a7784d))
* improve TUI menus, share output, and update flow ([2d46059](https://github.com/net2share/dnstm/commit/2d46059aba61d13400ad5969fb52009d741f9e93))
* **vaydns:** add full VayDNS config support to TUI and CLI ([7e70d37](https://github.com/net2share/dnstm/commit/7e70d37633447f90e19d7e005731a670b9312d10))
* **vaydns:** add queue-size, kcp-window-size, queue-overflow, log-level ([fae0e84](https://github.com/net2share/dnstm/commit/fae0e8457ed1dea6e338b1296746b580f1401e2d))
* **vaydns:** add record-type support ([0f16054](https://github.com/net2share/dnstm/commit/0f1605412bd44cc0961ef2874bdb11804700d2f5))


### Bug Fixes

* enforce domain uniqueness only in multi mode ([d009f7e](https://github.com/net2share/dnstm/commit/d009f7e7095b6bc301b9626190de33324cb63050))
* **vaydns:** add missing status display, config load, and e2e support ([231be0b](https://github.com/net2share/dnstm/commit/231be0bb337428301aae16ca2f591dd19e833ddd))
* **vaydns:** improve TUI labels and queue-size minimum ([8f6f04b](https://github.com/net2share/dnstm/commit/8f6f04b82b2bf075e19578ac26d7c67fad48f96a))
* **vaydns:** include transport-specific fields in share links ([a366f17](https://github.com/net2share/dnstm/commit/a366f174c74a0a2141d84b0941960a461170950c))
* **vaydns:** integrate with update, install, uninstall, and status systems ([2361b41](https://github.com/net2share/dnstm/commit/2361b4149e027930b9d1f67afcf813d4e9b6fbab))
* **vaydns:** version bump, kebab-case flags, display info, re-exports ([b96de6b](https://github.com/net2share/dnstm/commit/b96de6b5dfe22bc7244167c2c229b4cf38402bdf))

## [0.6.8](https://github.com/net2share/dnstm/compare/v0.6.7...v0.6.8) (2026-03-06)


### Features

* add SOCKS5 authentication for built-in backend ([#70](https://github.com/net2share/dnstm/issues/70)) ([236c30d](https://github.com/net2share/dnstm/commit/236c30d39523f15da4a75b6d203411d487822c6b))
* add tunnel share command with dnst:// URL scheme ([#66](https://github.com/net2share/dnstm/issues/66)) ([f8f8076](https://github.com/net2share/dnstm/commit/f8f8076eda05f8a41485cc8d1b6b6dead9157bcf))
* make MTU configurable in TUI interactive flow ([#69](https://github.com/net2share/dnstm/issues/69)) ([6022421](https://github.com/net2share/dnstm/commit/60224214c8ecb6abffc1e4034b22b0299465fc23))

## [0.6.7](https://github.com/net2share/dnstm/compare/v0.6.6...v0.6.7) (2026-02-26)


### Bug Fixes

* bump sshtun-user to v0.3.5 ([#63](https://github.com/net2share/dnstm/issues/63)) ([500b896](https://github.com/net2share/dnstm/commit/500b8963201f527e83fdb10cef0f372000799662))

## [0.6.6](https://github.com/net2share/dnstm/compare/v0.6.5...v0.6.6) (2026-02-24)


### Features

* add remote e2e test script with named phases ([cf9ec70](https://github.com/net2share/dnstm/commit/cf9ec700cad4b822a4f37080df30c1abc8f27baf))


### Bug Fixes

* pass --force to update when user confirms in install script ([a702ce0](https://github.com/net2share/dnstm/commit/a702ce0b95c80c7df2c129205cfed0eaf82b0a77))

## [0.6.5](https://github.com/net2share/dnstm/compare/v0.6.4...v0.6.5) (2026-02-14)


### Features

* add separators and external tools section to main menu ([#50](https://github.com/net2share/dnstm/issues/50)) ([73bf7fa](https://github.com/net2share/dnstm/commit/73bf7fad94518ee24958b550c86ce7ea2e522f02))
* couple tunnel start/stop with enable/disable ([87d61da](https://github.com/net2share/dnstm/commit/87d61dab274a458ff578a8ab4b2541bda1d8a964))


### Bug Fixes

* read from /dev/tty and auto-install binaries in install script ([fb872ba](https://github.com/net2share/dnstm/commit/fb872ba7e19ac04c102135456aaf0757a909b858))

## [0.6.4](https://github.com/net2share/dnstm/compare/v0.6.3...v0.6.4) (2026-02-07)


### Features

* fix TUI flickering between menu transitions ([5e9af93](https://github.com/net2share/dnstm/commit/5e9af937cd379bead89e5b41a3d95d75cb6b5f46))

## [0.6.3](https://github.com/net2share/dnstm/compare/v0.6.2...v0.6.3) (2026-02-06)


### Features

* add update command with pinned binary versions ([#43](https://github.com/net2share/dnstm/issues/43)) ([0c8fdfd](https://github.com/net2share/dnstm/commit/0c8fdfd690e8aca47e38cd505dec3d14939cf850))


### Bug Fixes

* detect correct nobody group for microsocks service ([69c0e35](https://github.com/net2share/dnstm/commit/69c0e35b0ddade5f14b3b184f3c01f182df4b7e0))

## [0.6.2](https://github.com/net2share/dnstm/compare/v0.6.1...v0.6.2) (2026-02-01)


### Bug Fixes

* improve install UX and fix uninstall/tunnel-add bugs ([49b0955](https://github.com/net2share/dnstm/commit/49b0955d5fac7b180457fd3dee94b73405706f4a))

## [0.6.1](https://github.com/net2share/dnstm/compare/v0.6.0...v0.6.1) (2026-02-01)


### Features

* enhance config load with cleanup and path validation ([98c70d1](https://github.com/net2share/dnstm/commit/98c70d17e0ea7c9467c10fe836f758d1f0c7be0b))

## [0.6.0](https://github.com/net2share/dnstm/compare/v0.5.0...v0.6.0) (2026-02-01)


### ⚠ BREAKING CHANGES

* separate tunnels from backends
* migrate to action-based architecture

### Features

* add TUI progress views with scrolling and centralized binary manager ([d566b78](https://github.com/net2share/dnstm/commit/d566b78c22589d079e3c0bbf85de5d87aa6a1fd5))


### Code Refactoring

* migrate to action-based architecture ([3f43347](https://github.com/net2share/dnstm/commit/3f4334779a6f1ef892f87f934cf242b05d565e00))
* separate tunnels from backends ([dca42e7](https://github.com/net2share/dnstm/commit/dca42e79d2355833c1284629d0d73719ee02ba8f))

## [0.5.0](https://github.com/net2share/dnstm/compare/v0.4.1...v0.5.0) (2026-01-29)


### ⚠ BREAKING CHANGES

* restructure architecture with router, transport instances, and standalone sshtun-user ([#35](https://github.com/net2share/dnstm/issues/35))
* rewrite architecture with router and transport instances ([#33](https://github.com/net2share/dnstm/issues/33))

### Features

* restructure architecture with router, transport instances, and standalone sshtun-user ([#35](https://github.com/net2share/dnstm/issues/35)) ([37e609e](https://github.com/net2share/dnstm/commit/37e609ecc01ef788fa3c9e8eade2da36bfdcc56a))
* rewrite architecture with router and transport instances ([#33](https://github.com/net2share/dnstm/issues/33)) ([dd923bf](https://github.com/net2share/dnstm/commit/dd923bfcfe187004f8a57876f43912fae2394461))

## [0.4.1](https://github.com/net2share/dnstm/compare/v0.4.0...v0.4.1) (2026-01-27)


### Bug Fixes

* prefer glibc microsocks build and restart services on reconfig ([#30](https://github.com/net2share/dnstm/issues/30)) ([f8d8138](https://github.com/net2share/dnstm/commit/f8d8138f19d6d13d0404216953d171cd377cb423))

## [0.4.0](https://github.com/net2share/dnstm/compare/v0.3.0...v0.4.0) (2026-01-27)


### ⚠ BREAKING CHANGES

* add Shadowsocks provider and consolidate user management ([#28](https://github.com/net2share/dnstm/issues/28))

### Features

* add Shadowsocks provider and consolidate user management ([#28](https://github.com/net2share/dnstm/issues/28)) ([fec1b1e](https://github.com/net2share/dnstm/commit/fec1b1e512ea0c2eb4b121cd985975aad2819b39))

## [0.3.0](https://github.com/net2share/dnstm/compare/v0.2.0...v0.3.0) (2026-01-25)


### ⚠ BREAKING CHANGES

* Provider installation no longer automatically sets up SOCKS proxy or SSH tunnel users. These are now managed separately.

### Features

* decouple SOCKS and SSH user management from providers ([#20](https://github.com/net2share/dnstm/issues/20)) ([9ba6a6a](https://github.com/net2share/dnstm/commit/9ba6a6ac2584d5a7f41b7e40e1546386e31ffbf0))

## [0.2.0](https://github.com/net2share/dnstm/compare/v0.1.3...v0.2.0) (2026-01-25)


### ⚠ BREAKING CHANGES

* add Slipstream-Rust and improve SSH user management ([#19](https://github.com/net2share/dnstm/issues/19))

### Features

* add Slipstream-Rust and improve SSH user management ([#19](https://github.com/net2share/dnstm/issues/19)) ([ad5ba5b](https://github.com/net2share/dnstm/commit/ad5ba5b66d9f2217dce92545739601563a0fe531))
* switch dnstt binaries to GitHub releases ([#17](https://github.com/net2share/dnstm/issues/17)) ([b1f407c](https://github.com/net2share/dnstm/commit/b1f407c6d88446ad5404cce9cf1d385743137207))

## [0.1.3](https://github.com/net2share/dnstm/compare/v0.1.2...v0.1.3) (2026-01-24)


### Features

* rewrite CLI with Cobra, huh, and shared go-corelib/tui ([#15](https://github.com/net2share/dnstm/issues/15)) ([84058b4](https://github.com/net2share/dnstm/commit/84058b45849ce83a538d6d0f649eb72aff195ecb))

## [0.1.2](https://github.com/net2share/dnstm/compare/v0.1.1...v0.1.2) (2026-01-24)


### Features

* add CLI commands and integrate sshtun-user module ([#13](https://github.com/net2share/dnstm/issues/13)) ([908c80a](https://github.com/net2share/dnstm/commit/908c80ac41f52bbff67f4ccf3cf6173a5cf2f266))

## [0.1.1](https://github.com/net2share/dnstm/compare/v0.1.0...v0.1.1) (2026-01-22)


### Features

* add uninstall option to completely remove dnstt ([#10](https://github.com/net2share/dnstm/issues/10)) ([ed46431](https://github.com/net2share/dnstm/commit/ed46431793c21bc7045c1a405c71e0b861f189c9))

## 0.1.0 (2026-01-22)


### Features

* rewrite dnstm in Go ([701d3e1](https://github.com/net2share/dnstm/commit/701d3e105a3200fb16f8f9db2eeea45ac564b24d))
