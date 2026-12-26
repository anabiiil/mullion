# Logo sources and licences

The SVGs in this folder are the real logos of the frameworks, database
engines and tools Mullion shows. They are embedded in the binary (see
`../logos.go`), so the panel needs no network for them. Nothing here was
drawn by hand. Each file was taken from one of two open icon sets, with
only the metadata (title, comments, editor data) and surplus whitespace
removed; for the Simple Icons files a `fill` with the brand colour was
added to the root `<svg>`, because those icons ship uncoloured.

The logos are trademarks of their owners and appear only to name the
software they stand for.

## Devicon, version 2.16.0 (MIT licence)

<https://github.com/devicons/devicon> · `icons/<name>/<name>-original.svg`
from `https://cdn.jsdelivr.net/gh/devicons/devicon@v2.16.0/`

| File | Devicon icon |
| --- | --- |
| laravel, symfony, drupal, yii, cakephp, php, astro, gatsby, angular, qwik, react, express | same name |
| nuxt | nuxtjs |
| next | nextjs |
| svelte | svelte (also used for SvelteKit, whose mark is the Svelte one) |
| nest | nestjs |
| solid | solidjs |
| vue | vuejs |
| vite | vitejs |
| node | nodejs |
| mysql, mariadb, redis | same name |
| postgres | postgresql |
| mongo | mongodb |

## Devicon, version 2.18.0 (MIT licence)

Same project; FrankenPHP's icon is not in 2.16.0.
`https://cdn.jsdelivr.net/gh/devicons/devicon@v2.18.0/icons/frankenphp/frankenphp-original.svg`

| File | Devicon icon |
| --- | --- |
| frankenphp | frankenphp |

## Simple Icons, version 16.41.0 (CC0 1.0 licence)

<https://github.com/simple-icons/simple-icons> · `icons/<slug>.svg` from
`https://cdn.jsdelivr.net/npm/simple-icons@16.41.0/`

| File | Slug | Brand colour added |
| --- | --- | --- |
| codeigniter | codeigniter | #EF4223 |
| remix | remix | #000000 |
| phpmyadmin | phpmyadmin | #6C78AF |
| adminer | adminer | #34567C |
| wordpress | wordpress | #21759B |
| caddy | caddy | #1F88C0 |

## Simple Icons, version 11.0.0 (CC0 1.0 licence)

SQL Server's slug was removed from Simple Icons in later versions, so this
one file comes from the last release that has it
(`https://cdn.jsdelivr.net/npm/simple-icons@11.0.0/icons/microsoftsqlserver.svg`).
Devicon's SQL Server icon was tried first, but its grey and near-white
strokes all but vanish on a light tile.

| File | Slug | Brand colour added |
| --- | --- | --- |
| mssql | microsoftsqlserver | #CC2927 |

## Not available

Neither set has a logo for Slim, Mailpit, pgAdmin, mongo-express or
phpRedisAdmin, so the panel keeps its existing mark for those. Composer's
logo exists in both sets but is a detailed illustration (about 40 KB) that
turns to mush at tile size, so it is not used either.

## Devicon licence text

Devicon 2.16.0 and 2.18.0 carry the same licence (`LICENSE` in the
repository):

```
The MIT License (MIT)

Copyright (c) 2015 konpa

Permission is hereby granted, free of charge, to any person obtaining a copy of
this software and associated documentation files (the "Software"), to deal in
the Software without restriction, including without limitation the rights to
use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
the Software, and to permit persons to whom the Software is furnished to do so,
subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
```

Simple Icons is released under CC0 1.0 (public domain dedication,
<https://creativecommons.org/publicdomain/zero/1.0/>), which needs no
notice; it is listed above for traceability.
