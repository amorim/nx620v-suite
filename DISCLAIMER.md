# Aviso Legal e Isenção de Responsabilidade

Leia este documento com atenção antes de clonar, compilar, instalar ou executar qualquer componente do **nx620v-suite** (interface web, CLI Python, scripts auxiliares ou comandos documentados).

Ao utilizar este software ou qualquer informação técnica contida neste repositório, você declara ter ciência integral dos riscos envolvidos e concorda em assumir **responsabilidade exclusiva e integral** por toda e qualquer consequência direta ou indireta decorrente do seu uso.

---

## 1. Finalidade do projeto

O **nx620v-suite** é um projeto independente de pesquisa técnica, estudo de interoperabilidade e diagnóstico em bancada, desenvolvido exclusivamente para uso em equipamentos de propriedade do próprio usuário ou em ambientes de laboratório devidamente autorizados.

Nada neste repositório constitui recomendação comercial, instrução para burlar certificações, homologações ou contratos de prestação de serviço, tampouco garantia de funcionamento em qualquer versão específica de hardware ou firmware.

## 2. Riscos físicos, térmicos, elétricos e de dano permanente ao equipamento

Este software expõe propositalmente interfaces de baixo nível do TP-Link NX620v, do SoC MediaTek MT6890/T750, do baseband Quectel RG500L-EU e dos transceptores Wi-Fi MediaTek MT7915 — incluindo comandos marcados como `[PERIGO]` e `[NVRAM]`. O uso inadequado pode causar:

- **Dano físico irreversível ao hardware (queima de componentes)**: comandos de transmissão contínua ou calibração RF (como `AT+ERFTX`, `AT+ECAL` e modos `ATE` no driver Wi-Fi) sem atenuador ou carga casada de 50 Ohm podem destruir amplificadores de potência (PAs), front-ends RF e chaves de antena em poucos segundos.
- **Sobreaquecimento e desgaste térmico**: desligar ou limitar a ventoinha interna (`/lib/fan_speed`), pausar o `thermal_engine` ou travar a CPU em frequência máxima (`performance`) pode elevar a temperatura do SoC, PMIC, PAs e rádios além das margens térmicas projetadas pelo fabricante, provocando throttling severo, redução de vida útil ou falha permanente.
- **Perda de conectividade, corrupção de NVRAM e *brick***: gravações via `AT+EMMCHLCK`, `AT+EPBSEH`, `AT+ESBP`, `AT+ECFGSET`, `AT+EGMR`, `AT+QBOOTMODE`, `AT+QFOTAUPG`, `nvram_test`, `devmem` ou manipulação direta de partições MTD/UBI podem deixar o modem sem registro na rede celular, corromper calibrações de fábrica ou impedir a inicialização do roteador de forma irrecuperável sem equipamento de regravação em bancada.
- **Perda de garantia**: a utilização de acesso root, alteração de parâmetros não expostos pelo fabricante ou interrupção de serviços internos (como atualização automática e agentes de gerenciamento) pode anular a garantia do equipamento junto ao fabricante ou à operadora.

## 3. Legislação, homologação e fiscalização de telecomunicações

O espectro eletromagnético é um bem público regulado por lei. No Brasil, o uso de equipamentos de radiocomunicação e radiação restrita está sujeito às normas da **Anatel** (incluindo regulamentos de avaliação da conformidade, homologação e limites técnicos aplicáveis a equipamentos de radiação restrita e estações terminais), bem como às legislações equivalentes em outros países (FCC, ETSI/CE, ISED, etc.).

Ao operar qualquer recurso deste projeto, **cabe exclusivamente ao usuário** verificar e cumprir todas as obrigações legais da sua jurisdição, especialmente quanto a:

- **Limites de potência (EIRP), canais permitidos e domínio regulatório (`CountryCode` / `regulatoryDomain`)**: alterar o código de país ou a potência de transmissão fora das faixas autorizadas para o seu território pode configurar operação irregular passível de autuação, apreensão de equipamento e sanções administrativas ou penais pela autoridade fiscalizadora.
- **Canais DFS (802.11h) e largura de 160 MHz em 5 GHz**: faixas compartilhadas com radares meteorológicos, aeronáuticos e militares exigem detecção de radar (DFS) e tempo de escuta (CAC) ativos. Desabilitar mecanismos de proteção ou operar em canais proibidos pode causar **interferência prejudicial** em serviços críticos de segurança.
- **Redes celulares, serviços satelitais (Direct-to-Cell) e identificadores**: o usuário é o único responsável por respeitar os termos de uso da sua operadora, não tentar acessar redes ou serviços para os quais não possua autorização, e jamais alterar identificadores protegidos por lei (como IMEI) em desacordo com a legislação vigente.

## 4. Efeitos de radiofrequência (RF) e interferência eletromagnética

Emissões de radiofrequência em potência elevada, antenas externas de alto ganho mal instaladas ou testes em modo de bancada podem:

- gerar níveis de exposição a campos eletromagnéticos acima dos limites recomendados para o público geral caso o usuário permaneça em proximidade imediata das antenas durante transmissão contínua;
- provocar interferência eletromagnética em equipamentos eletrônicos próximos, enlaces de terceiros, sistemas médicos ou serviços de radionavegação.

Mantenha distância segura de antenas durante ensaios RF, utilize cargas fantasma / câmaras blindadas quando aplicável e nunca opere transmissores fora das especificações legais.

## 5. Ausência de vínculo e marcas registradas

Este projeto **não possui qualquer afiliação, patrocínio, aprovação ou suporte** por parte da TP-Link, MediaTek, Quectel, Realtek, Anatel, SpaceX/Starlink ou de qualquer operadora de telecomunicações. Todas as marcas, nomes comerciais, modelos e protocolos citados pertencem aos seus respectivos detentores e são mencionados estritamente com finalidade descritiva e técnica.

## 6. Isenção total de garantias e limitação de responsabilidade

Em consonância com as seções 15 e 16 da licença **GNU General Public License v3.0** ([LICENSE](LICENSE)):

> Este software é fornecido **"NO ESTADO EM QUE SE ENCONTRA" ("AS IS")**, sem garantia de qualquer tipo, expressa ou implícita, incluindo, mas não se limitando a, garantias implícitas de comercialização, adequação a uma finalidade específica ou não violação.

Em nenhuma hipótese o autor ou quaisquer contribuidores serão responsabilizados por danos diretos, indiretos, incidentais, especiais, exemplares ou consequenciais — incluindo danos físicos ao equipamento, perda de dados, interrupção de conectividade, lucros cessantes, danos à saúde por exposição indevida a RF, interferência em terceiros, multas, sanções regulatórias, apreensões ou processos judiciais — decorrentes do uso ou da incapacidade de uso deste software ou de sua documentação, ainda que avisados da possibilidade de tais danos.

**Se você não concorda integralmente com estes termos, não utilize este software.**
