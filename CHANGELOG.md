# Changelog

## [0.1.1](https://github.com/weaveplatform/spaceweave-v0-poc/compare/v0.1.0...v0.1.1) (2026-12-10)


### Features

* **admin:** add dashboard collections ([#166](https://github.com/weaveplatform/spaceweave-v0-poc/issues/166)) ([2ffe281](https://github.com/weaveplatform/spaceweave-v0-poc/commit/2ffe281c808f838932d4d374a6fd74db34dbc849))
* **admin:** redesign access management and navigation ([#165](https://github.com/weaveplatform/spaceweave-v0-poc/issues/165)) ([723efd0](https://github.com/weaveplatform/spaceweave-v0-poc/commit/723efd0083f92e8757bc470aa50d65af5331089f))
* **api:** expose the contextual admin dashboard ([#163](https://github.com/weaveplatform/spaceweave-v0-poc/issues/163)) ([b7d6ee5](https://github.com/weaveplatform/spaceweave-v0-poc/commit/b7d6ee59e8530082db22627e77a71a8341354b09))
* **web:** add the contextual admin dashboard ([#164](https://github.com/weaveplatform/spaceweave-v0-poc/issues/164)) ([057f5c5](https://github.com/weaveplatform/spaceweave-v0-poc/commit/057f5c535da04ddda9829358a5e49821fc6dc37d))
* **web:** guide first-time setup ([#152](https://github.com/weaveplatform/spaceweave-v0-poc/issues/152)) ([1795e20](https://github.com/weaveplatform/spaceweave-v0-poc/commit/1795e2019220e29420959fc16a8b5009c5ea09ef))
* **web:** integrate floor plans into Workplace ([#167](https://github.com/weaveplatform/spaceweave-v0-poc/issues/167)) ([264bfdb](https://github.com/weaveplatform/spaceweave-v0-poc/commit/264bfdb290a318689f8baa5854cee75f2e9b640b))

## 0.1.0 (2026-12-09)


### ⚠ BREAKING CHANGES

* **identity:** role assignments and their operator routes are gone; the operator API gains /policies, /principals, /guardrails and /policy-validation, and groups and application tokens no longer require capabilities.

### Features

* accept drawings and check formats on the drop ([f5147d8](https://github.com/weaveplatform/spaceweave-v0-poc/commit/f5147d880a97b507bf8ed83fcc0ba55b1ecb3f9a))
* add drawing formats ([7053412](https://github.com/weaveplatform/spaceweave-v0-poc/commit/70534124e93d29e26712bf100a0e57ba3447fa57))
* add product and operator REST APIs with remote CLI ([#41](https://github.com/weaveplatform/spaceweave-v0-poc/issues/41)) ([76e47b0](https://github.com/weaveplatform/spaceweave-v0-poc/commit/76e47b0925187b0f1eed71d7fdeea8f6031797fe))
* add spaceweave serve with an upload and review API ([3d0a306](https://github.com/weaveplatform/spaceweave-v0-poc/commit/3d0a306bc905defb2c43960f52cae3a8e3488216))
* add the spaceweave floor-plan tracer ([14ebd4a](https://github.com/weaveplatform/spaceweave-v0-poc/commit/14ebd4a2c376137a1391e99320b94f04476ef786))
* **api:** declare the runtime resources stream in the operator contract ([#133](https://github.com/weaveplatform/spaceweave-v0-poc/issues/133)) ([189f52c](https://github.com/weaveplatform/spaceweave-v0-poc/commit/189f52ce303f9db41206c49e0a9cdeb2b437cdc9)), closes [#123](https://github.com/weaveplatform/spaceweave-v0-poc/issues/123)
* **branding:** configurable and editable branding API ([#52](https://github.com/weaveplatform/spaceweave-v0-poc/issues/52)) ([6754174](https://github.com/weaveplatform/spaceweave-v0-poc/commit/6754174bd5a0c853fb111fdb622455aff2658ef8))
* **cli:** print the server's live memory and CPU with operator resources ([#136](https://github.com/weaveplatform/spaceweave-v0-poc/issues/136)) ([48e1e57](https://github.com/weaveplatform/spaceweave-v0-poc/commit/48e1e5702326131d41bdd6c48ce072c0ceab5d95)), closes [#127](https://github.com/weaveplatform/spaceweave-v0-poc/issues/127)
* consolidate floor viewing and review workflows ([#26](https://github.com/weaveplatform/spaceweave-v0-poc/issues/26)) ([1705b1d](https://github.com/weaveplatform/spaceweave-v0-poc/commit/1705b1db6bb91ac5467f2ba0aeaffb6a10631c6f))
* cut walls that obscure the focused room ([#25](https://github.com/weaveplatform/spaceweave-v0-poc/issues/25)) ([4dbe4fd](https://github.com/weaveplatform/spaceweave-v0-poc/commit/4dbe4fd532a227c42ac918cc3cb9ba965aa21cc6))
* **events:** domain events with the audit log and event subscriptions as readers ([#74](https://github.com/weaveplatform/spaceweave-v0-poc/issues/74)) ([7fc0f8d](https://github.com/weaveplatform/spaceweave-v0-poc/commit/7fc0f8dbda58ac19f6f4a8b872e6dedd68dd3681))
* floor packages with space plans registered to the drawing ([1cfa263](https://github.com/weaveplatform/spaceweave-v0-poc/commit/1cfa26382ddf40b680d235cda6b6068872bf0d07))
* floor packages with space plans registered to the drawing ([c17154d](https://github.com/weaveplatform/spaceweave-v0-poc/commit/c17154d39bf873012c519c142ff53e1570c89988))
* **floorplans:** compress JSON responses and revalidate floor models with an ETag ([#108](https://github.com/weaveplatform/spaceweave-v0-poc/issues/108)) ([6b9ca92](https://github.com/weaveplatform/spaceweave-v0-poc/commit/6b9ca923dd0d515ec85b5cf513e820cb7269fd7b))
* **floorplans:** save, publish and discard layout edits, and delete floorplans ([#47](https://github.com/weaveplatform/spaceweave-v0-poc/issues/47)) ([9eebbc0](https://github.com/weaveplatform/spaceweave-v0-poc/commit/9eebbc0361aedfe2f85201197a66997574856bdf))
* **floorplans:** stable furniture ids and locker, table and tree types ([#46](https://github.com/weaveplatform/spaceweave-v0-poc/issues/46)) ([3b7f6ae](https://github.com/weaveplatform/spaceweave-v0-poc/commit/3b7f6ae6d4308dc9110ce24e51f60fe2594082e2))
* highlight desks on hover and selection ([03c6a8d](https://github.com/weaveplatform/spaceweave-v0-poc/commit/03c6a8d0461b54ad6b63b5c2ad4d68da129ca8d8))
* highlight desks on hover and selection ([662d237](https://github.com/weaveplatform/spaceweave-v0-poc/commit/662d237e783c5735cda8fc21ea9ddf3ba45aa7a7))
* **identity:** choose Entra ID, Google Workspace or Okta for single sign-on ([#64](https://github.com/weaveplatform/spaceweave-v0-poc/issues/64)) ([0034339](https://github.com/weaveplatform/spaceweave-v0-poc/commit/00343395d7764e5fd8cb86b56181cc8af09150aa))
* **identity:** policy-based access control with Cedar (trial A) ([#71](https://github.com/weaveplatform/spaceweave-v0-poc/issues/71)) ([129a02f](https://github.com/weaveplatform/spaceweave-v0-poc/commit/129a02f5339aabc864b64e9c2f2241545ec9df38))
* **identity:** single sign-on with OIDC (Microsoft Entra ID) ([#63](https://github.com/weaveplatform/spaceweave-v0-poc/issues/63)) ([946d38b](https://github.com/weaveplatform/spaceweave-v0-poc/commit/946d38be68f780d99cf7b543698d084b81071323))
* label-seeded spaces ([3f13cd1](https://github.com/weaveplatform/spaceweave-v0-poc/commit/3f13cd1aa229a3504a79e0837aff8ac3c944bbe2))
* label-seeded spaces ([041aad2](https://github.com/weaveplatform/spaceweave-v0-poc/commit/041aad2c87895c7b448cea0e0112b01c358f55d1))
* layer profiles and a layers panel ([00b823e](https://github.com/weaveplatform/spaceweave-v0-poc/commit/00b823e2ab9c7c9bb4d640692ee2a0978f68deff))
* layer profiles and a layers panel ([d6a0341](https://github.com/weaveplatform/spaceweave-v0-poc/commit/d6a0341554b17a75693a87eeb701d26f63fe7f9a))
* **operations:** stream the server's memory and CPU to operators ([#134](https://github.com/weaveplatform/spaceweave-v0-poc/issues/134)) ([48c27d4](https://github.com/weaveplatform/spaceweave-v0-poc/commit/48c27d4d6432f606b6ccb37b21a4a7b6a2079d04)), closes [#126](https://github.com/weaveplatform/spaceweave-v0-poc/issues/126)
* **platform:** add content-addressed blob storage with fs, S3, GCS and Azure backends ([#44](https://github.com/weaveplatform/spaceweave-v0-poc/issues/44)) ([e63ad04](https://github.com/weaveplatform/spaceweave-v0-poc/commit/e63ad0451a613decb976235f3237317821d9a211))
* **platform:** export the server's memory, CPU and tasks as OpenTelemetry metrics ([#142](https://github.com/weaveplatform/spaceweave-v0-poc/issues/142)) ([24a6d9b](https://github.com/weaveplatform/spaceweave-v0-poc/commit/24a6d9bd6390ccaeefdfccefa62bb3614d3f352e)), closes [#139](https://github.com/weaveplatform/spaceweave-v0-poc/issues/139)
* **platform:** push metrics and traces to an OpenTelemetry Collector when an endpoint is set ([#141](https://github.com/weaveplatform/spaceweave-v0-poc/issues/141)) ([7e9c17b](https://github.com/weaveplatform/spaceweave-v0-poc/commit/7e9c17b98332d838bb2c477b65fa8c86c9e8289d)), closes [#138](https://github.com/weaveplatform/spaceweave-v0-poc/issues/138)
* **platform:** read the server's memory and CPU once a second while anyone listens ([#132](https://github.com/weaveplatform/spaceweave-v0-poc/issues/132)) ([b6c3954](https://github.com/weaveplatform/spaceweave-v0-poc/commit/b6c395489e6151cdf576ad08f251845c7ebde39c))
* **platform:** SQL storage with PostgreSQL and SQLite ([#59](https://github.com/weaveplatform/spaceweave-v0-poc/issues/59)) ([9162efd](https://github.com/weaveplatform/spaceweave-v0-poc/commit/9162efdc6d845deeaa8a72ef284cbe7a4fe33bdf))
* preserve registered spaces and add measured tracing trials ([0035d8a](https://github.com/weaveplatform/spaceweave-v0-poc/commit/0035d8a7dbc15aa9fa072d7b9d08c01b4cfcbe6b))
* preserve registered spaces and measure tracing improvements ([33b6b18](https://github.com/weaveplatform/spaceweave-v0-poc/commit/33b6b18bf73d33819e8ec189a8b94becd7e97397))
* read DWG drawings and trace real plans more accurately ([95d6ed1](https://github.com/weaveplatform/spaceweave-v0-poc/commit/95d6ed14ed63408ef6c707717d31b91f0ae65a57))
* read DWG drawings and trace real plans more accurately ([4792bc1](https://github.com/weaveplatform/spaceweave-v0-poc/commit/4792bc1d65eea72dc4e0ebed0ee2dbf2170f70f7))
* **sdk:** thin layer over the generated clients, with cost classes ([#80](https://github.com/weaveplatform/spaceweave-v0-poc/issues/80)) ([80e0557](https://github.com/weaveplatform/spaceweave-v0-poc/commit/80e0557ff9b5c38bd1a7d8b60f35cc3e50e2a84d))
* **sdk:** wrap every operation and verify event subscription deliveries ([#79](https://github.com/weaveplatform/spaceweave-v0-poc/issues/79)) ([fda96bd](https://github.com/weaveplatform/spaceweave-v0-poc/commit/fda96bdd393fb703ed895caef9e8562d68d03703))
* spaces as zones or enclosed rooms ([d821fb2](https://github.com/weaveplatform/spaceweave-v0-poc/commit/d821fb275aa4ad21f000cd67593ef003eb4f8cdc))
* spaces as zones or enclosed rooms ([fa96588](https://github.com/weaveplatform/spaceweave-v0-poc/commit/fa96588d417704a714220d6be6fd12e706fd597f))
* trace plans deterministically, with no API key ([f34da9a](https://github.com/weaveplatform/spaceweave-v0-poc/commit/f34da9a6abe7354ed4b502b0ba6f6e555a09e6f9))
* trace plans deterministically, with no API key ([94792e3](https://github.com/weaveplatform/spaceweave-v0-poc/commit/94792e3a994c08a373815dc0702809db72750ab5))
* trace voids, façade strips, room names and furniture from real CAD ([054a03b](https://github.com/weaveplatform/spaceweave-v0-poc/commit/054a03bb8ebb020d391551391c6c11432ea1b7d0))
* trace voids, façade strips, room names and furniture from real CAD ([925ecd3](https://github.com/weaveplatform/spaceweave-v0-poc/commit/925ecd34a3f7225dfbbf5247a2e25e27e1388a8e))
* **web:** add a generated large floor example for performance work ([#107](https://github.com/weaveplatform/spaceweave-v0-poc/issues/107)) ([cc58a06](https://github.com/weaveplatform/spaceweave-v0-poc/commit/cc58a0672b7690b3ec6e1eb772bbf88afc662da9)), closes [#87](https://github.com/weaveplatform/spaceweave-v0-poc/issues/87)
* **web:** add a performance overlay to the floor page ([#120](https://github.com/weaveplatform/spaceweave-v0-poc/issues/120)) ([3684ea3](https://github.com/weaveplatform/spaceweave-v0-poc/commit/3684ea3eed8a7b420153ace1a5465105fae51faf))
* **web:** add isometric floor plan trial microsite ([b94f0b9](https://github.com/weaveplatform/spaceweave-v0-poc/commit/b94f0b9e1ee521acbbc42e182967dc371abbb298))
* **web:** add isometric floor plan trial microsite ([5f5a7bf](https://github.com/weaveplatform/spaceweave-v0-poc/commit/5f5a7bfc3f5049e7fefb453f61d268c2cc76279a))
* **web:** add switchable skins to the floor plan trial ([53762a0](https://github.com/weaveplatform/spaceweave-v0-poc/commit/53762a066693e381a126ab66afffb5f2c9082a37))
* **web:** add the corporate floor plan ([75f60b0](https://github.com/weaveplatform/spaceweave-v0-poc/commit/75f60b073181407408d18c9f51f5da1a5dbc2b89))
* **web:** add the New Urban Suites third-floor plan ([f667589](https://github.com/weaveplatform/spaceweave-v0-poc/commit/f667589618991a98e8d3ead1c3fb688383c84b99))
* **web:** add the physical therapy clinic plan ([f259315](https://github.com/weaveplatform/spaceweave-v0-poc/commit/f2593155a4af407963d61545bddd94bc995df56d))
* **web:** admin page for the organisation, sites, buildings and floors ([#55](https://github.com/weaveplatform/spaceweave-v0-poc/issues/55)) ([3ff9e97](https://github.com/weaveplatform/spaceweave-v0-poc/commit/3ff9e977f463aa0d0e7f11d82791fa1bb054fbb4))
* **web:** draw floor plans with WebGL2 under an SVG overlay ([#118](https://github.com/weaveplatform/spaceweave-v0-poc/issues/118)) ([62f82a6](https://github.com/weaveplatform/spaceweave-v0-poc/commit/62f82a6b87ebbec20a990a959eacc9bf4db33dd9))
* **web:** drop a plan on the page and review drafts there ([e8dddc1](https://github.com/weaveplatform/spaceweave-v0-poc/commit/e8dddc17e8504ea9a9549b66ac4d39e0d1f3032f))
* **web:** graph GPU time per frame in the performance overlay ([#131](https://github.com/weaveplatform/spaceweave-v0-poc/issues/131)) ([9f5bd1c](https://github.com/weaveplatform/spaceweave-v0-poc/commit/9f5bd1c7d00ff226b8007162622a6ea04da39f61))
* **web:** group and user pages with membership management ([#73](https://github.com/weaveplatform/spaceweave-v0-poc/issues/73)) ([bd0fa3a](https://github.com/weaveplatform/spaceweave-v0-poc/commit/bd0fa3a647d853ac876f55efdb2f82681c3ee527))
* **web:** layout editor with multi-select, lasso, drag, palette and duplicate ([#48](https://github.com/weaveplatform/spaceweave-v0-poc/issues/48)) ([1530216](https://github.com/weaveplatform/spaceweave-v0-poc/commit/1530216794da51a2e65b3b1120c98320dd274e4f))
* **web:** load generated plans from a catalogue ([386e926](https://github.com/weaveplatform/spaceweave-v0-poc/commit/386e92641fd38d35a973d6acbf87f11e215ad70c))
* **web:** measure every interaction on the large floor with a browser trial ([#109](https://github.com/weaveplatform/spaceweave-v0-poc/issues/109)) ([d7c7de6](https://github.com/weaveplatform/spaceweave-v0-poc/commit/d7c7de605c3a294a7508993d59fdde7718834c7a))
* **web:** say how a generated plan was traced ([6cf3cd6](https://github.com/weaveplatform/spaceweave-v0-poc/commit/6cf3cd68b63be80ca0e512f5a9de94e418fd7356))
* **web:** sign-in, first-user setup and access administration ([#62](https://github.com/weaveplatform/spaceweave-v0-poc/issues/62)) ([6b7c8e3](https://github.com/weaveplatform/spaceweave-v0-poc/commit/6b7c8e34b4ca00547b6f54d40a0ddcf389b30d37))
* **web:** stream the server's memory and CPU into the performance overlay ([#135](https://github.com/weaveplatform/spaceweave-v0-poc/issues/135)) ([84e5a5f](https://github.com/weaveplatform/spaceweave-v0-poc/commit/84e5a5f56f31178c7775f7862382d04cba88b5f1))
* **web:** support multiple floor plans in the trial ([b2596e9](https://github.com/weaveplatform/spaceweave-v0-poc/commit/b2596e9a3e07e4b7105b124b17eb8b405a65b4b2))
* **web:** theme modes and picker with Backstage-style data attributes ([#51](https://github.com/weaveplatform/spaceweave-v0-poc/issues/51)) ([7002bdd](https://github.com/weaveplatform/spaceweave-v0-poc/commit/7002bdd32442a28ee0fc7b3d98abadf46f2e2154))
* **workplace:** organisations, sites, buildings and floors API ([#54](https://github.com/weaveplatform/spaceweave-v0-poc/issues/54)) ([3c39e75](https://github.com/weaveplatform/spaceweave-v0-poc/commit/3c39e75afd40f0186bae50fbf2eb53ef32b52623))


### Bug Fixes

* align door leaves and preserve package slab footprints ([3da7863](https://github.com/weaveplatform/spaceweave-v0-poc/commit/3da786314bad337c5d07d2816dcda3c4ccb82f3e))
* align door leaves and preserve package slab footprints ([2b7f6b7](https://github.com/weaveplatform/spaceweave-v0-poc/commit/2b7f6b7d5e516d5b1d3ead9964caf07062182cfa))
* **catalog:** wait out Windows file-sharing conflicts on catalogue files ([#53](https://github.com/weaveplatform/spaceweave-v0-poc/issues/53)) ([9037583](https://github.com/weaveplatform/spaceweave-v0-poc/commit/903758390438f0d76aae9015d9b1ca8d19bfed5a))
* close rooms that merged through doorways and short wall ends ([496c67c](https://github.com/weaveplatform/spaceweave-v0-poc/commit/496c67ca5bac940c6371bda844f9a0786409c0b7))
* close rooms that merged through doorways and short wall ends ([8f22f61](https://github.com/weaveplatform/spaceweave-v0-poc/commit/8f22f6117526242456fa0b0f9f1f78bc9784a0cb))
* **containertest:** start again when the shared reaper was stopping ([#58](https://github.com/weaveplatform/spaceweave-v0-poc/issues/58)) ([cdc2828](https://github.com/weaveplatform/spaceweave-v0-poc/commit/cdc2828314f34b7d1410ba2cc6902acf9360b7fb))
* **floorplans:** trace a crossed, labelled void as an empty hole ([#50](https://github.com/weaveplatform/spaceweave-v0-poc/issues/50)) ([226c3bf](https://github.com/weaveplatform/spaceweave-v0-poc/commit/226c3bf80387452e25c80be006147bb24d7a1161))
* keep layer names readable in the layers panel ([0cbda94](https://github.com/weaveplatform/spaceweave-v0-poc/commit/0cbda94830d211e060a220677eb03ab0a10c1c90))
* make the catalog and CLI tests pass on Windows ([3d4ba03](https://github.com/weaveplatform/spaceweave-v0-poc/commit/3d4ba031f78fb92f487fc3bfcd3525fa161f5836))
* preserve measured wall thickness through graph cleaning ([1f1aa65](https://github.com/weaveplatform/spaceweave-v0-poc/commit/1f1aa65246cf8b5eaffa2937e842ea396b6c1516))
* preserve measured wall thickness through graph cleaning ([3a5eaf4](https://github.com/weaveplatform/spaceweave-v0-poc/commit/3a5eaf4787025de51705354eb53f455ff53bcec5))
* preserve registered bays and filter narrow room remnants ([43a1b74](https://github.com/weaveplatform/spaceweave-v0-poc/commit/43a1b741e1b51de786ff86534a1991fe4183c220))
* preserve registered bays and filter narrow room remnants ([d92e177](https://github.com/weaveplatform/spaceweave-v0-poc/commit/d92e1772db31aa65bd0af3770e55729353ee4c25))


### Performance Improvements

* avoid document-wide order queries for furniture faces ([93b57b2](https://github.com/weaveplatform/spaceweave-v0-poc/commit/93b57b230402dd62597f72ef15c9be1f87242e68))
* reduce work during floor build animations ([64b42e6](https://github.com/weaveplatform/spaceweave-v0-poc/commit/64b42e6ecddc7edf9d2ff5cdde7f093e3fe58962))
* reduce work during floor build animations ([af3c012](https://github.com/weaveplatform/spaceweave-v0-poc/commit/af3c012826a49de69091fe765b357dc427ded8b9))
* **web:** draw the floor's shadow and tile grid without a live blur or a line per tile ([#117](https://github.com/weaveplatform/spaceweave-v0-poc/issues/117)) ([3364561](https://github.com/weaveplatform/spaceweave-v0-poc/commit/33645616c5059a8d1eac5f893f8fcc88247f17bf)), closes [#92](https://github.com/weaveplatform/spaceweave-v0-poc/issues/92)
* **web:** drop skin filters and the shadow blur whenever the floor moves ([#113](https://github.com/weaveplatform/spaceweave-v0-poc/issues/113)) ([b57a459](https://github.com/weaveplatform/spaceweave-v0-poc/commit/b57a4597babaf4f1681a98148ad4465fe427343c))
* **web:** make layout editor selection scale with what is selected ([#115](https://github.com/weaveplatform/spaceweave-v0-poc/issues/115)) ([19324b9](https://github.com/weaveplatform/spaceweave-v0-poc/commit/19324b913aa12653eb7f83f5bd2946e7e873a976))
* **web:** move the floor as one layer during pan and zoom ([#111](https://github.com/weaveplatform/spaceweave-v0-poc/issues/111)) ([9073405](https://github.com/weaveplatform/spaceweave-v0-poc/commit/9073405946570ca3e439be7ebdd221924904af1d)), closes [#89](https://github.com/weaveplatform/spaceweave-v0-poc/issues/89)
* **web:** set floor plan stroke widths from the zoom level ([#114](https://github.com/weaveplatform/spaceweave-v0-poc/issues/114)) ([6d064d1](https://github.com/weaveplatform/spaceweave-v0-poc/commit/6d064d1f0017ea4af21f4c93ec613daf1ba9995e))
* **web:** show layout selection with colour instead of a filter per face ([#112](https://github.com/weaveplatform/spaceweave-v0-poc/issues/112)) ([e395e4f](https://github.com/weaveplatform/spaceweave-v0-poc/commit/e395e4f7d3d72f82ac051e81cebe13d0f83bd17d))
* **web:** skip hover work and tooltip layout while the floor is panned or zoomed ([#116](https://github.com/weaveplatform/spaceweave-v0-poc/issues/116)) ([179a228](https://github.com/weaveplatform/spaceweave-v0-poc/commit/179a2284375de28625a528cd4768eb269990f0dc))

## Changelog

release-please maintains this file from conventional commit messages.
