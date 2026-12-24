# Como configurar Starlink Direct-to-Cell (Turbo Attach)

No Brasil, o serviço Direct-to-Cell (parceria Vivo / Starlink) opera em 4G LTE na banda B7, **EARFCN 3425** (2687,5 MHz, 5 MHz), PLMN **72435**. Como cada satélite LEO fica visível por poucos minutos — e com o PCI mudando entre feixes e passagens — dois problemas costumam derrubar testes em CPEs domésticos:

1. Travar PCI impede o modem de pegar o satélite seguinte.
2. O processo padrão de subida de dados do firmware (esperando dual-stack IPv4v6, timeout de roteamento e watchdog `mobiledog`) demora tempo demais; quando o IP finalmente sobe, o feixe já está indo embora.

O modo **Starlink D2D + Turbo Attach** do `nx620v-suite` ataca os dois gargalos de uma vez.

## O que o modo Turbo Attach faz

Ao clicar em **Lock Starlink (3425)** no banner superior (ou na aba dedicada **Starlink D2D**), o serviço `StarlinkHunterService` executa em sequência:

1. **Pausa o `mobiledog`** (`killall -STOP mobiledog`) para evitar que o watchdog reinicie o modem/roteador enquanto o equipamento fica sem sinal entre passagens.
2. **Trava o rádio em 4G Only + Banda B7 + EARFCN 3425 sem PCI** (`AT+ERAT=3`, `AT+EPBSEH` só B7, `AT+EMMCHLCK=1,7,0,3425,,3`).
3. **Ajusta o Initial Attach APN para IPv4-only** (`pdp_type=1`, `roaming_type=1` na APN `zap.vivo.com.br`): no LTE, o endereço IPv4 nasce dentro do próprio procedimento de *Attach*, eliminando a espera extra por SLAAC/DHCPv6.
4. **Habilita o Fast PDN Dialer via `ubus`**: ao receber qualquer evento de registro em `ril.unsol.nw.data`, dispara imediatamente:
   ```sh
   ubus call modem_pdn start '{"apn":"zap.vivo.com.br","pincode":"","user":"","password":"","auth_type":0,"ip_type":1}'
   ```
5. **Acelera o polling para 1 segundo** e registra no SQLite (`starlink_passes`) o início, fim, melhor RSRP/SINR, PCIs vistos, se pegou IPv4 e o tempo de attach em milissegundos.
6. **Keepalive leve opcional**: evita que o modem caia para `RRC IDLE` no meio da janela útil do satélite.

## Dicas práticas para o teste

- **PLMN manual (`72435`)**: deixe desmarcado na primeira tentativa (muitas vezes o registro automático no EARFCN 3425 isolado já resolve). Se o SIM recusar registrar automaticamente, ative a opção **Forçar PLMN manual** e verifique o arquivo `EF_FPLMN` (`6F7B`) na aba **SMS / SIM** para checar se `72435` não foi gravado como proibido pelo aparelho anterior.
- **Alerta sonoro**: mantenha a caixa **Áudio** marcada no banner para ouvir um aviso assim que qualquer célula surgir no EARFCN 3425.
- **Voltar para a rede terrestre**: clique em **Restaurar 5G** no banner superior. O fluxo remove `AT+EMMCHLCK=0`, restaura as bandas padrão, devolve o IA APN para `IPv4v6`, retoma o `mobiledog` (`SIGCONT`) e volta o RAT escolhido.
