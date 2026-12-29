> [!CAUTION]
> # ⚠️ USE POR SUA CONTA E RISCO
>
> **Este programa é EXPERIMENTAL, NÃO OFICIAL e vem SEM NENHUMA GARANTIA.**
>
> **Os autores não assumem NENHUMA responsabilidade** pelo uso, incluindo: aparelho danificado ou inutilizado, perda de garantia, bloqueio de linha, perda de perfis ou códigos de eSIM, falta de internet, perda de dados e descumprimento de regras da operadora ou da Anatel.
>
> **Ele roda como root no seu roteador** e altera modem, Wi-Fi, ventoinha e eSIM. Se você não sabe desfazer uma configuração errada, **não instale**.
>
> Sem vínculo com a TP-Link, a Quectel, a MediaTek ou as operadoras. Valem também as seções 15 e 16 da GNU GPL 3.0 (arquivo `LICENSE`).

## O que é

O painel do [nx620v-suite](https://github.com/londresarthur/nx620v-suite) em um binário único, que roda dentro do TP-Link NX620v, sem PC. É um porte não oficial.

## O que foi testado

| No aparelho (NX620v, firmware 1.3.0) | Só em simulação |
|---|---|
| leituras de rede, SIM, eSIM, Wi-Fi e hardware; terminal | **todos os ajustes**, API da TP-Link, download de eSIM, 160 MHz |

Não tem Speedtest, NetLoad, Anatel nem a calibração E0 de 160 MHz. O painel não volta sozinho quando o roteador reinicia.

## Instalar ou atualizar

Baixe o código desta versão (**Source code**, abaixo) e rode, com Python 3.9 ou mais novo:

```sh
python nx-router/instalar.py
```

O script baixa o binário daqui, confere o SHA-256, envia por SSH e guarda a versão anterior. Para desinstalar: `python nx-router/instalar.py remover`.

**Não exponha a porta 8620 à internet.** O PIN dá acesso total ao roteador e trafega sem criptografia.

## Licença

GNU GPL 3.0. Os componentes de terceiros estão em `THIRD_PARTY_LICENSES.txt`. O binário foi compilado pelo GitHub a partir do código desta tag.
