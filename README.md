<div align="center">

<img src="docs/images/logo.png" width="140" alt="The mark of capiflow: the head of a capybara">

# capiflow

**Automate work on your own server: workflows, tables, small apps, and an assistant that builds them with you.**

[![License: Apache 2.0](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)
[![CI](https://github.com/capikit/capiflow/actions/workflows/ci.yml/badge.svg)](https://github.com/capikit/capiflow/actions/workflows/ci.yml)
[![Security](https://github.com/capikit/capiflow/actions/workflows/security.yml/badge.svg)](https://github.com/capikit/capiflow/actions/workflows/security.yml)
[![Go](https://img.shields.io/badge/Go-single%20binary-00ADD8.svg)](https://go.dev/)
[![Platform](https://img.shields.io/badge/Platform-Linux-lightgrey.svg)](https://kernel.org/)

[English](#english) · [Português](#português) · [Español](#español)

</div>

---

<a name="english"></a>

## 🇺🇸 English

> capiflow is in beta (0.x): it works and it is tested, and things may still change before 1.0. There is no signed release yet, so the installer finds nothing to install: until then, build it from the code.

A workflow is a list of steps that runs by itself: at a time of day, when somebody sends a form, when another program calls, when a message arrives. You ask for it in plain words, draw it on the screen or write it in a file. All three make the same thing.

![A workflow on the screen: an order arrives, it is saved in a table, and when it is large the team gets an e-mail](docs/images/editor.png)

### Why it exists

- **One place:** workflows move the information, tables keep it and apps show it. There is one program to install, with no other database, web server or account at another company.
- **Nothing hidden:** the assistant builds with ready steps and blocks, not with a page of code that nobody can change later. You see each step, open it and correct it.
- **Careful:** a change waits as a draft until you publish it. Each run keeps what every step received and gave, and a run can wait for a person to say yes.
- **Yours:** the data is in one folder of your server. Passwords and keys are kept encrypted, and each person sees only the workspaces they belong to.

The panel is in English, Portuguese and Spanish, for a computer and for a phone.

It has two sisters, and each works alone: [capibox](https://github.com/capikit/capibox) runs the containers of a server, and [capiops](https://github.com/capikit/capiops) looks after many servers over SSH.

### Install

On a server, this installs it and starts it as a service. It needs a 64-bit Linux, PC or ARM, with systemd:

```bash
curl -fsSL https://raw.githubusercontent.com/capikit/capiflow/main/deploy/install.sh | sudo sh -s -- --server
```

On your own computer, this installs only the command, for you alone and without root:

```bash
curl -fsSL https://raw.githubusercontent.com/capikit/capiflow/main/deploy/install.sh | sh
```

To build it from the code you need [Go](https://go.dev) 1.27 and [Bun](https://bun.sh) 1.5 or newer. `make build` makes `dist/capiflow`.

[Install it](docs/guide/install.md) goes on from here: a domain with HTTPS, the first account, and what to do on a network that the internet does not reach.

### The first five minutes

This runs on your own computer, with Linux and without root. The second line makes the master key, which encrypts the passwords you save:

```bash
curl -fsSL https://raw.githubusercontent.com/capikit/capiflow/main/deploy/install.sh | sh
capiflow local keygen > ~/capiflow.key
chmod 600 ~/capiflow.key
capiflow local run --master-key-file ~/capiflow.key
```

**1. Create your account.** Open `http://127.0.0.1:7272` and fill in the page. This first account is the administrator.

**2. Write a workflow.** Save this as `quotes.yaml`. A form asks for a name and a request, and each answer goes into a table:

```yaml
table: quotes
columns:
  - {name: name, type: text}
  - {name: request, type: text}
  - {name: answered, type: boolean}
---
workflow: Quote requests
steps:
  - name: Ask for a quote
    type: trigger.form
    with:
      path: quote
      title: Ask for a quote
      fields:
        - {label: Name, name: name, required: true}
        - {label: "What do you need?", name: request, type: textarea, required: true}
  - name: Save the request
    type: table.insert
    with:
      table: quotes
      values:
        name: "{{ $json.name }}"
        request: "{{ $json.request }}"
```

**3. Put it to work.** In another terminal, this makes the table and the workflow, and switches the workflow on:

```bash
capiflow apply -f quotes.yaml --publish
```

**4. Use it.** Open `http://127.0.0.1:7272/form/quote`, fill it in and send it. Then see that it ran, and what it saved:

```bash
capiflow execution
capiflow table row list quotes
```

The same workflow is in the panel, under **Automations**, where you can go on with the mouse. `Ctrl+C` in the first terminal stops the server, and what you made stays.

On the computer of the server, the command needs no sign-in. From another one, `capiflow login https://capiflow.example.com` opens the browser once and asks you to confirm.

### An app with a table

A table keeps rows, like a sheet of a spreadsheet. Workflows write in it, people open it under **Data**, and apps show it:

![The orders of a shop in a table, with the day, the channel, the customer and the total of each one](docs/images/data.png)

An app is a page made of blocks: numbers, charts, lists, forms and buttons. This one shows the requests, and lets you mark the ones you answered. Save it as `app.yaml`:

```yaml
app: Quotes
slug: quotes
access: internal
pages:
  - title: Quotes
    blocks:
      - {type: stat, x: 0, y: 0, w: 4, h: 3, with: {label: Requests, table: quotes, op: count}}
      - type: table
        x: 0
        y: 3
        w: 12
        h: 8
        with: {title: All requests, table: quotes, columns: "name, request, answered", edit: true}
```

```bash
capiflow apply -f app.yaml
capiflow app
```

The second command says where it opens. An app can be for your team, for who has a link, or for everyone, and can have an address of its own, such as `quotes.example.com`.

![An app that shows the sales of a shop: numbers, a chart for each day and one for each channel](docs/images/app.png)

### The assistant

Give it a model to think with, in **Settings** → **Workspace** → **AI providers**: a key of an AI service, or a model that runs on a computer of yours. Then write what you want in the box of the first page:

> Every Monday at 8, send me an e-mail with the quotes that nobody answered.

It builds the workflow on the screen while you watch, tests it, corrects what went wrong and asks when it cannot decide. It never publishes: that is yours to do. The round button on every page opens it again, to change an app, to explain why a run failed or to answer how something works. From a terminal it is `capiflow assistant ask`.

An AI agent of your own can work here too, at the address of the server followed by `/api/v1/mcp`. See [Connect an AI agent](docs/guide/mcp.md).

### With a capibox

Workflows, tables, apps and code in JavaScript need nothing else. Connect a [capibox](https://github.com/capikit/capibox) for what needs a container: code in Python and other languages, a program that converts a file in the middle of a workflow, or each push to git that puts a new version of a program to work.

![A workflow that delivers a shop: the code changes and is brought to the capibox, its image is built, the files of the repository are applied, and the shop starts again](docs/images/deploy.png)

[Use a capibox](docs/guide/capibox.md) shows how to connect one, and [Deploy from git](docs/guide/deploy-from-git.md) builds a workflow like this from beginning to end.

### The commands

| I want to | Command |
|---|---|
| See how everything is | `capiflow status` |
| Run a workflow now | `capiflow workflow run "Quote requests" --data '{"name": "Ana Lima"}'` |
| See the runs that failed | `capiflow execution --status error` |
| Go back to an earlier version | `capiflow workflow restore "Quote requests" 1` |
| Ask the assistant | `capiflow assistant ask "Why did the last run fail?"` |
| Bring a spreadsheet in | `capiflow table import customers customers.csv --create` |
| See what a file would change | `capiflow diff -f quotes.yaml` |
| Write everything to a file | `capiflow export -o everything.yaml` |
| See how a step is written | `capiflow explain table.insert` |
| Change workspace or server | `capiflow use` |
| Make a backup | `capiflow admin backup create` |
| Update the server | `capiflow admin update` |

The commands follow a single rule: **the kind of thing and what to do with it**, like `capiflow workflow list`. All of them have `--help`. [The capiflow command](docs/guide/cli.md) says the rest.

### The guide

[The user guide](docs/guide/README.md) starts from zero, for people who never saw a server and for those who run one. The assistant answers from it too.

- **To begin:** [What capiflow is](docs/guide/what-it-is.md), [Your first automation](docs/guide/first-automation.md), [Your first screen](docs/guide/first-screen.md) and [Ideas to start with](docs/guide/ideas.md).
- **To build:** [Ask the assistant](docs/guide/assistant.md), [Workflows](docs/guide/workflows.md), [When they start](docs/guide/triggers.md), [Tables](docs/guide/tables.md), [Apps](docs/guide/apps.md) and [Integrations](docs/guide/integrations.md).
- **To look after a server:** [Install it](docs/guide/install.md), [Settings](docs/guide/configure.md), [Backups](docs/guide/backups.md), [Update it](docs/guide/update.md) and [Keep it safe](docs/guide/safety.md).
- **For developers:** [Files](docs/guide/yaml.md), [The REST API](docs/guide/api.md), [All the steps](docs/guide/steps.md) and [Write an integration](docs/guide/write-an-integration.md).
- **When it does not work:** [When something goes wrong](docs/guide/problems.md).

### Change capiflow

[AGENTS.md](AGENTS.md) has the rules and says where each thing is, for people and for AI agents. [The other pages](docs/README.md) say how it works inside, and how to add a step or a module. A security problem is reported as [SECURITY.md](SECURITY.md) says.

### License

[Apache 2.0](LICENSE), and [NOTICE](NOTICE) names what comes from others.

---

<a name="português"></a>

## 🇧🇷 Português

**Automatize o trabalho no seu próprio servidor: fluxos, tabelas, pequenos apps e um assistente que monta tudo com você.**

> O capiflow está em beta (0.x): funciona e é testado, e ainda pode mudar antes da versão 1.0. Ainda não há uma versão assinada, e o instalador não encontra o que instalar: até lá, compile a partir do código.

Um fluxo é uma lista de passos que roda sozinha: em uma hora do dia, quando alguém envia um formulário, quando outro programa chama, quando chega uma mensagem. Você pede com as suas palavras, desenha na tela ou escreve em um arquivo. Os três jeitos fazem a mesma coisa.

![Um fluxo na tela: um pedido chega, é salvo em uma tabela, e quando é grande a equipe recebe um e-mail](docs/images/editor.png)

### Por que ele existe

- **Um lugar só:** os fluxos movem as informações, as tabelas guardam e os apps mostram. Há um programa para instalar, sem outro banco de dados, servidor web nem conta em outra empresa.
- **Nada escondido:** o assistente monta com passos e blocos prontos, e não com uma página de código que ninguém consegue mudar depois. Você vê cada passo, abre e corrige.
- **Cuidadoso:** uma mudança espera como rascunho até você publicar. Cada execução guarda o que cada passo recebeu e entregou, e pode esperar uma pessoa dizer sim.
- **Seu:** os dados ficam em uma pasta do seu servidor. As senhas e chaves ficam cifradas, e cada pessoa vê só os workspaces de que faz parte.

O painel é em inglês, português e espanhol, para computador e celular.

Ele tem dois irmãos, e cada um funciona sozinho: o [capibox](https://github.com/capikit/capibox) roda os contêineres de um servidor, e o [capiops](https://github.com/capikit/capiops) cuida de vários servidores por SSH.

### Instalação

Em um servidor, isto instala e deixa rodando como serviço. Precisa de um Linux de 64 bits, PC ou ARM, com systemd:

```bash
curl -fsSL https://raw.githubusercontent.com/capikit/capiflow/main/deploy/install.sh | sudo sh -s -- --server
```

No seu computador, isto instala só o comando, para você e sem root:

```bash
curl -fsSL https://raw.githubusercontent.com/capikit/capiflow/main/deploy/install.sh | sh
```

Para montar a partir do código, você precisa de [Go](https://go.dev) 1.27 e [Bun](https://bun.sh) 1.5 ou mais novo. `make build` cria `dist/capiflow`.

[Instalar](docs/guide/install.md) continua daqui: um domínio com HTTPS, a primeira conta, e o que fazer em uma rede aonde a internet não chega.

### Os primeiros cinco minutos

Isto roda no seu computador, com Linux e sem root. A segunda linha cria a chave mestra, que cifra as senhas que você guardar:

```bash
curl -fsSL https://raw.githubusercontent.com/capikit/capiflow/main/deploy/install.sh | sh
capiflow local keygen > ~/capiflow.key
chmod 600 ~/capiflow.key
capiflow local run --master-key-file ~/capiflow.key
```

**1. Crie a sua conta.** Abra `http://127.0.0.1:7272` e preencha a página. Esta primeira conta é a do administrador.

**2. Escreva um fluxo.** Salve isto como `quotes.yaml`. Um formulário pergunta o nome e o pedido, e cada resposta vai para uma tabela:

```yaml
table: quotes
columns:
  - {name: name, type: text}
  - {name: request, type: text}
  - {name: answered, type: boolean}
---
workflow: Quote requests
steps:
  - name: Ask for a quote
    type: trigger.form
    with:
      path: quote
      title: Ask for a quote
      fields:
        - {label: Name, name: name, required: true}
        - {label: "What do you need?", name: request, type: textarea, required: true}
  - name: Save the request
    type: table.insert
    with:
      table: quotes
      values:
        name: "{{ $json.name }}"
        request: "{{ $json.request }}"
```

**3. Ponha para funcionar.** Em outro terminal, isto cria a tabela e o fluxo, e liga o fluxo:

```bash
capiflow apply -f quotes.yaml --publish
```

**4. Use.** Abra `http://127.0.0.1:7272/form/quote`, preencha e envie. Depois veja que ele rodou, e o que salvou:

```bash
capiflow execution
capiflow table row list quotes
```

O mesmo fluxo está no painel, em **Automações**, onde você pode continuar com o mouse. `Ctrl+C` no primeiro terminal encerra o servidor, e o que você fez fica.

No computador do servidor, o comando não precisa de login. De outro, `capiflow login https://capiflow.example.com` abre o navegador uma vez e pede para você confirmar.

### Um app com uma tabela

Uma tabela guarda linhas, como uma folha de planilha. Os fluxos escrevem nela, as pessoas a abrem em **Dados**, e os apps a mostram:

![Os pedidos de uma loja em uma tabela, com o dia, o canal, o cliente e o total de cada um](docs/images/data.png)

Um app é uma página feita de blocos: números, gráficos, listas, formulários e botões. Este mostra os pedidos, e deixa marcar os que você já respondeu. Salve como `app.yaml`:

```yaml
app: Quotes
slug: quotes
access: internal
pages:
  - title: Quotes
    blocks:
      - {type: stat, x: 0, y: 0, w: 4, h: 3, with: {label: Requests, table: quotes, op: count}}
      - type: table
        x: 0
        y: 3
        w: 12
        h: 8
        with: {title: All requests, table: quotes, columns: "name, request, answered", edit: true}
```

```bash
capiflow apply -f app.yaml
capiflow app
```

O segundo comando diz onde ele abre. Um app pode ser da sua equipe, de quem tem um link ou de todo mundo, e pode ter um endereço próprio, como `quotes.example.com`.

![Um app que mostra as vendas de uma loja: números, um gráfico por dia e um por canal](docs/images/app.png)

### O assistente

Dê a ele um modelo para pensar, em **Configurações** → **Workspace** → **Provedores de IA**: uma chave de um serviço de IA, ou um modelo que roda em um computador seu. Depois escreva o que quer na caixa da primeira página:

> Toda segunda às 8h, me mande um e-mail com os orçamentos que ninguém respondeu.

Ele monta o fluxo na tela enquanto você olha, testa, corrige o que deu errado e pergunta quando não consegue decidir. Ele nunca publica: isso é com você. O botão redondo em todas as páginas o abre de novo, para mudar um app, explicar por que uma execução falhou ou responder como algo funciona. No terminal é `capiflow assistant ask`.

Um agente de IA seu também pode trabalhar aqui, no endereço do servidor seguido de `/api/v1/mcp`. Veja [Conectar um agente de IA](docs/guide/mcp.md).

### Com um capibox

Fluxos, tabelas, apps e código em JavaScript não precisam de mais nada. Conecte um [capibox](https://github.com/capikit/capibox) para o que precisa de um contêiner: código em Python e outras linguagens, um programa que converte um arquivo no meio de um fluxo, ou cada push no git que põe no ar uma versão nova de um programa.

![Um fluxo que entrega uma loja: o código muda e é levado ao capibox, a imagem é montada, os arquivos do repositório são aplicados, e a loja inicia de novo](docs/images/deploy.png)

[Usar um capibox](docs/guide/capibox.md) mostra como conectar um, e [Entregar a partir do git](docs/guide/deploy-from-git.md) monta um fluxo como este do começo ao fim.

### Os comandos

| Eu quero | Comando |
|---|---|
| Ver como está tudo | `capiflow status` |
| Rodar um fluxo agora | `capiflow workflow run "Quote requests" --data '{"name": "Ana Lima"}'` |
| Ver as execuções que falharam | `capiflow execution --status error` |
| Voltar para uma versão anterior | `capiflow workflow restore "Quote requests" 1` |
| Perguntar ao assistente | `capiflow assistant ask "Why did the last run fail?"` |
| Trazer uma planilha | `capiflow table import customers customers.csv --create` |
| Ver o que um arquivo mudaria | `capiflow diff -f quotes.yaml` |
| Gravar tudo em um arquivo | `capiflow export -o everything.yaml` |
| Ver como se escreve um passo | `capiflow explain table.insert` |
| Mudar de workspace ou de servidor | `capiflow use` |
| Fazer um backup | `capiflow admin backup create` |
| Atualizar o servidor | `capiflow admin update` |

Os comandos seguem uma regra só: **o tipo de coisa e o que fazer com ela**, como `capiflow workflow list`. Todos têm `--help`. [O comando capiflow](docs/guide/cli.md) conta o resto.

### O guia

[O guia do usuário](docs/guide/README.md) começa do zero, para quem nunca viu um servidor e para quem cuida de um. Ele está em inglês, e o assistente responde a partir dele no seu idioma.

- **Para começar:** [O que é o capiflow](docs/guide/what-it-is.md), [Sua primeira automação](docs/guide/first-automation.md), [Sua primeira tela](docs/guide/first-screen.md) e [Ideias para começar](docs/guide/ideas.md).
- **Para montar:** [Pedir ao assistente](docs/guide/assistant.md), [Fluxos](docs/guide/workflows.md), [Quando eles começam](docs/guide/triggers.md), [Tabelas](docs/guide/tables.md), [Apps](docs/guide/apps.md) e [Integrações](docs/guide/integrations.md).
- **Para cuidar de um servidor:** [Instalar](docs/guide/install.md), [Configurações](docs/guide/configure.md), [Backups](docs/guide/backups.md), [Atualizar](docs/guide/update.md) e [Manter seguro](docs/guide/safety.md).
- **Para quem programa:** [Arquivos](docs/guide/yaml.md), [A API REST](docs/guide/api.md), [Todos os passos](docs/guide/steps.md) e [Escrever uma integração](docs/guide/write-an-integration.md).
- **Quando não funciona:** [Quando algo dá errado](docs/guide/problems.md).

### Mudar o capiflow

[AGENTS.md](AGENTS.md) tem as regras e diz onde está cada coisa, para pessoas e para agentes de IA. [As outras páginas](docs/README.md) dizem como ele funciona por dentro, e como adicionar um passo ou um módulo. Para avisar sobre um problema de segurança, veja [SECURITY.md](SECURITY.md).

### Licença

[Apache 2.0](LICENSE), e [NOTICE](NOTICE) diz o que vem de outros.

---

<a name="español"></a>

## 🇪🇸 Español

**Automatiza el trabajo en tu propio servidor: flujos, tablas, pequeñas apps y un asistente que lo monta todo contigo.**

> capiflow está en beta (0.x): funciona y está probado, y todavía puede cambiar antes de la versión 1.0. Todavía no hay una versión firmada, y el instalador no encuentra qué instalar: hasta entonces, compílalo a partir del código.

Un flujo es una lista de pasos que se ejecuta sola: a una hora del día, cuando alguien envía un formulario, cuando otro programa llama, cuando llega un mensaje. Lo pides con tus palabras, lo dibujas en la pantalla o lo escribes en un archivo. Las tres formas hacen lo mismo.

![Un flujo en la pantalla: llega un pedido, se guarda en una tabla, y cuando es grande el equipo recibe un correo](docs/images/editor.png)

### Por qué existe

- **Un solo lugar:** los flujos mueven la información, las tablas la guardan y las apps la muestran. Hay un programa que instalar, sin otra base de datos, servidor web ni cuenta en otra empresa.
- **Nada escondido:** el asistente monta con pasos y bloques ya hechos, y no con una página de código que nadie puede cambiar después. Ves cada paso, lo abres y lo corriges.
- **Cuidadoso:** un cambio espera como borrador hasta que lo publicas. Cada ejecución guarda lo que cada paso recibió y entregó, y puede esperar a que una persona diga que sí.
- **Tuyo:** los datos están en una carpeta de tu servidor. Las contraseñas y claves se guardan cifradas, y cada persona ve solo los espacios de trabajo a los que pertenece.

El panel está en inglés, portugués y español, para ordenador y móvil.

Tiene dos hermanos, y cada uno funciona solo: [capibox](https://github.com/capikit/capibox) ejecuta los contenedores de un servidor, y [capiops](https://github.com/capikit/capiops) cuida de muchos servidores por SSH.

### Instalación

En un servidor, esto lo instala y lo deja en marcha como servicio. Necesita un Linux de 64 bits, PC o ARM, con systemd:

```bash
curl -fsSL https://raw.githubusercontent.com/capikit/capiflow/main/deploy/install.sh | sudo sh -s -- --server
```

En tu ordenador, esto instala solo el comando, para ti y sin root:

```bash
curl -fsSL https://raw.githubusercontent.com/capikit/capiflow/main/deploy/install.sh | sh
```

Para compilarlo desde el código necesitas [Go](https://go.dev) 1.27 y [Bun](https://bun.sh) 1.5 o más nuevo. `make build` crea `dist/capiflow`.

[Instalarlo](docs/guide/install.md) sigue desde aquí: un dominio con HTTPS, la primera cuenta, y qué hacer en una red a la que internet no llega.

### Los primeros cinco minutos

Esto se ejecuta en tu ordenador, con Linux y sin root. La segunda línea crea la clave maestra, que cifra las contraseñas que guardas:

```bash
curl -fsSL https://raw.githubusercontent.com/capikit/capiflow/main/deploy/install.sh | sh
capiflow local keygen > ~/capiflow.key
chmod 600 ~/capiflow.key
capiflow local run --master-key-file ~/capiflow.key
```

**1. Crea tu cuenta.** Abre `http://127.0.0.1:7272` y rellena la página. Esta primera cuenta es la del administrador.

**2. Escribe un flujo.** Guarda esto como `quotes.yaml`. Un formulario pide el nombre y la petición, y cada respuesta va a una tabla:

```yaml
table: quotes
columns:
  - {name: name, type: text}
  - {name: request, type: text}
  - {name: answered, type: boolean}
---
workflow: Quote requests
steps:
  - name: Ask for a quote
    type: trigger.form
    with:
      path: quote
      title: Ask for a quote
      fields:
        - {label: Name, name: name, required: true}
        - {label: "What do you need?", name: request, type: textarea, required: true}
  - name: Save the request
    type: table.insert
    with:
      table: quotes
      values:
        name: "{{ $json.name }}"
        request: "{{ $json.request }}"
```

**3. Ponlo en marcha.** En otro terminal, esto crea la tabla y el flujo, y lo activa:

```bash
capiflow apply -f quotes.yaml --publish
```

**4. Úsalo.** Abre `http://127.0.0.1:7272/form/quote`, rellénalo y envíalo. Después mira que se ejecutó, y lo que guardó:

```bash
capiflow execution
capiflow table row list quotes
```

El mismo flujo está en el panel, en **Automatizaciones**, donde puedes seguir con el ratón. `Ctrl+C` en el primer terminal cierra el servidor, y lo que hiciste se queda.

En el ordenador del servidor, el comando no necesita iniciar sesión. Desde otro, `capiflow login https://capiflow.example.com` abre el navegador una vez y te pide que confirmes.

### Una app con una tabla

Una tabla guarda filas, como una hoja de cálculo. Los flujos escriben en ella, las personas la abren en **Datos**, y las apps la muestran:

![Los pedidos de una tienda en una tabla, con el día, el canal, el cliente y el total de cada uno](docs/images/data.png)

Una app es una página hecha de bloques: números, gráficos, listas, formularios y botones. Esta muestra las peticiones, y te deja marcar las que ya respondiste. Guárdala como `app.yaml`:

```yaml
app: Quotes
slug: quotes
access: internal
pages:
  - title: Quotes
    blocks:
      - {type: stat, x: 0, y: 0, w: 4, h: 3, with: {label: Requests, table: quotes, op: count}}
      - type: table
        x: 0
        y: 3
        w: 12
        h: 8
        with: {title: All requests, table: quotes, columns: "name, request, answered", edit: true}
```

```bash
capiflow apply -f app.yaml
capiflow app
```

El segundo comando dice dónde se abre. Una app puede ser para tu equipo, para quien tiene un enlace o para todo el mundo, y puede tener una dirección propia, como `quotes.example.com`.

![Una app que muestra las ventas de una tienda: números, un gráfico por día y uno por canal](docs/images/app.png)

### El asistente

Dale un modelo con el que pensar, en **Configuración** → **Espacio de trabajo** → **Proveedores de IA**: una clave de un servicio de IA, o un modelo que se ejecuta en un ordenador tuyo. Después escribe lo que quieres en la caja de la primera página:

> Cada lunes a las 8, mándame un correo con los presupuestos que nadie ha respondido.

Monta el flujo en la pantalla mientras miras, lo prueba, corrige lo que salió mal y pregunta cuando no puede decidir. Nunca publica: eso te toca a ti. El botón redondo de cada página lo abre de nuevo, para cambiar una app, explicar por qué falló una ejecución o responder cómo funciona algo. Desde un terminal es `capiflow assistant ask`.

Un agente de IA tuyo también puede trabajar aquí, en la dirección del servidor seguida de `/api/v1/mcp`. Mira [Conectar un agente de IA](docs/guide/mcp.md).

### Con un capibox

Los flujos, las tablas, las apps y el código en JavaScript no necesitan nada más. Conecta un [capibox](https://github.com/capikit/capibox) para lo que necesita un contenedor: código en Python y otros lenguajes, un programa que convierte un archivo en medio de un flujo, o cada push a git que pone en marcha una versión nueva de un programa.

![Un flujo que entrega una tienda: el código cambia y se lleva al capibox, se crea su imagen, se aplican los archivos del repositorio, y la tienda se inicia de nuevo](docs/images/deploy.png)

[Usar un capibox](docs/guide/capibox.md) enseña a conectar uno, y [Entregar desde git](docs/guide/deploy-from-git.md) monta un flujo como este de principio a fin.

### Los comandos

| Quiero | Comando |
|---|---|
| Ver cómo está todo | `capiflow status` |
| Ejecutar un flujo ahora | `capiflow workflow run "Quote requests" --data '{"name": "Ana Lima"}'` |
| Ver las ejecuciones que fallaron | `capiflow execution --status error` |
| Volver a una versión anterior | `capiflow workflow restore "Quote requests" 1` |
| Preguntar al asistente | `capiflow assistant ask "Why did the last run fail?"` |
| Traer una hoja de cálculo | `capiflow table import customers customers.csv --create` |
| Ver qué cambiaría un archivo | `capiflow diff -f quotes.yaml` |
| Escribir todo en un archivo | `capiflow export -o everything.yaml` |
| Ver cómo se escribe un paso | `capiflow explain table.insert` |
| Cambiar de espacio de trabajo o de servidor | `capiflow use` |
| Hacer una copia de seguridad | `capiflow admin backup create` |
| Actualizar el servidor | `capiflow admin update` |

Los comandos siguen una sola regla: **el tipo de cosa y qué hacer con ella**, como `capiflow workflow list`. Todos tienen `--help`. [El comando capiflow](docs/guide/cli.md) cuenta el resto.

### La guía

[La guía del usuario](docs/guide/README.md) empieza desde cero, para quien nunca vio un servidor y para quien cuida de uno. Está en inglés, y el asistente responde a partir de ella en tu idioma.

- **Para empezar:** [Qué es capiflow](docs/guide/what-it-is.md), [Tu primera automatización](docs/guide/first-automation.md), [Tu primera pantalla](docs/guide/first-screen.md) e [Ideas para empezar](docs/guide/ideas.md).
- **Para montar:** [Pedir al asistente](docs/guide/assistant.md), [Flujos](docs/guide/workflows.md), [Cuándo empiezan](docs/guide/triggers.md), [Tablas](docs/guide/tables.md), [Apps](docs/guide/apps.md) e [Integraciones](docs/guide/integrations.md).
- **Para cuidar de un servidor:** [Instalarlo](docs/guide/install.md), [Configuración](docs/guide/configure.md), [Copias de seguridad](docs/guide/backups.md), [Actualizarlo](docs/guide/update.md) y [Mantenerlo seguro](docs/guide/safety.md).
- **Para quien programa:** [Archivos](docs/guide/yaml.md), [La API REST](docs/guide/api.md), [Todos los pasos](docs/guide/steps.md) y [Escribir una integración](docs/guide/write-an-integration.md).
- **Cuando no funciona:** [Cuando algo sale mal](docs/guide/problems.md).

### Cambiar capiflow

[AGENTS.md](AGENTS.md) tiene las reglas y dice dónde está cada cosa, para personas y para agentes de IA. [Las otras páginas](docs/README.md) dicen cómo funciona por dentro, y cómo añadir un paso o un módulo. Para avisar de un problema de seguridad, mira [SECURITY.md](SECURITY.md).

### Licencia

[Apache 2.0](LICENSE), y [NOTICE](NOTICE) dice lo que viene de otros.
