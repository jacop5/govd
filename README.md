<h1 align="center">govd</h1>
<p align="center">
  <a href="https://github.com/jacop5/govd">
    <img alt="govd" title="govd" src="https://i.imgur.com/Vx8Psjn.png" width="450">
  </a>
</p>

<p align="center">
  extremely lightweight downloader, inside a telegram bot.<br>
  <strong>this fork is actually maintained, and the extractors listed below actually work.</strong>
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/github/license/jacop5/govd?style=flat-square" alt="license"></a>
  <a href="https://github.com/jacop5/govd/stargazers"><img src="https://img.shields.io/github/stars/jacop5/govd?style=flat-square" alt="stars"></a>
  <a href="https://github.com/jacop5/govd/forks"><img src="https://img.shields.io/github/forks/jacop5/govd?style=flat-square" alt="forks"></a>
  <a href="https://github.com/jacop5/govd/commits/main"><img src="https://img.shields.io/github/last-commit/jacop5/govd/main?style=flat-square" alt="last commit"></a>
  <img src="https://img.shields.io/badge/status-actually%20maintained-brightgreen?style=flat-square" alt="actually maintained">
  <img src="https://img.shields.io/badge/tested-with%20real%20downloads-blue?style=flat-square" alt="tested with real downloads">
</p>

## yes, this is a fork

this is [jacop5/govd](https://github.com/jacop5/govd), a fork of [govdbot/govd](https://github.com/govdbot/govd). it is **actually maintained**: the commits are right there, timestamped and everything.

"actually works" means the platforms below have been tested with real public posts and real media downloads. it does **not** mean every extractor is magic, websites will never change, or unsupported features have become supported through the power of README text.

## features

* plenty of extractors, including several verified outside the fever dream of a unit test
* extremely lightweight
    * minimal memory usage (~80MB)
    * minimal disk usage (~150MB)
* easy to deploy with docker
* highly configurable and extensible
* supports self hosted telegram bot api
* supports authentication for extractors
* available in private chats, groups and inline mode
* translation ready (i18n)

## tested extractors

these are the extraction paths verified in this fork, rather than merely hoped for:

| platform | verified behavior | caveats |
| --- | --- | --- |
| instagram | logged-out posts/reels and `/share/` links | stories are intentionally unsupported |
| tiktok | video extraction and short links | optional `TIKTOK_SESSIONID` for cases that require authentication |
| reddit | videos, galleries, GIFs, `redd.it` and `/s/` links | |
| twitter/x | logged-out extraction through fxtwitter | optional official API cookies take precedence when configured |
| threads | photos, videos, carousels, `.com`/`.net` posts and `/t/` short links | no account required |
| autoscout24 | public `/annunci/` listing photos and metadata | modern UUID, active listings only; no account required |
| subito | public listing photos, specs, seller and description | numeric `.htm` listing URLs; sold listings remain downloadable; no account required |

other extractors remain available; this table is a tested list, not an invitation to assume every website on earth is fixed forever.

## getting started

for a fresh installation, install [docker engine](https://docs.docker.com/engine/install/) with the compose plugin, then:

```bash
git clone https://github.com/jacop5/govd.git
cd govd
cp .env.example .env
nano .env # set BOT_TOKEN and replace DB_PASSWORD
docker compose up -d --build
```

compose builds this fork locally as `govd:local`; no registry or prebuilt image is needed. no inbound ports are published—telegram polling only needs outbound https.

check the logs with:

```bash
docker compose logs -f bot
```

for updates, run `git pull` followed by `docker compose up -d --build`. `private/config.yaml` is optional; do not copy `private/config-example.yaml` unchanged because its proxy values are placeholders. general background is also available in the [upstream wiki](https://github.com/govdbot/govd/wiki).

## migrating from v1

if you are migrating from govd v1 to v2, refer to the [migration tool](https://github.com/govdbot/migrate).

## community

- [this fork's issue tracker](https://github.com/jacop5/govd/issues) — for bugs in this fork
- [upstream project](https://github.com/govdbot/govd) — for the original project, not this fork's support queue

## license

this project is licensed under the [mit license](LICENSE).
