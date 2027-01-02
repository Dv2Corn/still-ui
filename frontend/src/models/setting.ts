import { ObjectUtil } from '@/utils';
import type {
  SubProfileMode,
  SubHostSortMode,
  SubClashAutoGroupType,
  SubProbeOrder,
  SubHwidNoIdPolicy,
  InboundListOrder,
  NetworkTrafficMode,
  WechatMode,
} from '@/schemas/setting';

export class AllSetting {
  webListen = '';
  webDomain = '';
  webPort = 2053;
  webCertFile = '';
  webKeyFile = '';
  webBasePath = '/';
  sessionMaxAge = 360;
  publicIpRefreshMinutes = 5;
  publicIpv6Detect = true;
  publicIpv4Override = '';
  publicIpv6Override = '';
  trustedProxyCIDRs = '127.0.0.1/32,::1/128';
  realityScanCandidates =
    'www.cloudflare.com:443,www.microsoft.com:443,www.amazon.com:443,aws.amazon.com:443,www.samsung.com:443,www.nvidia.com:443,www.amd.com:443,www.intel.com:443,www.sony.com:443,dl.google.com:443';
  ipLimitAllowlist = '';
  panelOutbound = '';
  networkTrafficMode: NetworkTrafficMode = 'legacy';
  networkTrafficInterface = '';
  pageSize = 25;
  expireDiff = 0;
  trafficDiff = 0;
  remarkTemplate = '{{INBOUND}}-{{EMAIL}}|📊{{TRAFFIC_LEFT}}|⏳{{DAYS_LEFT}}D';
  subShowIdentityOnAllLinks = false;
  subInfoNodeEnable = false;
  subHwidRejectWithConfig = false;
  subHwidManualImportOnPage = false;
  subHostSortMode: SubHostSortMode = 'inbound-first';
  subProbeOrder: SubProbeOrder = 'off';
  subProbeMinAgents = 0;
  subProbeStaleMinutes = 30;
  inboundListOrder: InboundListOrder = 'id';
  subCalendarExpireInclusive = false;
  subExpiredTemplate = '⛔ {{EMAIL}} | Expired: {{EXPIRE_DATE}}';
  subTrafficDepletedTemplate =
    '🚫 {{EMAIL}} | Traffic Depleted | {{TRAFFIC_USED}}/{{TRAFFIC_TOTAL}}';
  subHwidDefaultLimit = 0;
  subHwidNoIdPolicy: SubHwidNoIdPolicy = 'shared';
  subHwidExpireDays = 30;
  subHwidLimitNotice =
    'Device limit {{LIMIT}} reached. Remove a device in your account or ask the seller.';
  subHwidNoIdNotice =
    'This app sends no device ID. Use an app that does (Happ, v2rayTun) or ask the seller.';
  datepicker: 'gregorian' | 'jalalian' = 'gregorian';
  tgBotEnable = false;
  tgBotToken = '';
  tgBotAPIServer = '';
  tgBotChatId = '';
  tgRunTime = '@daily';
  tgBotBackup = false;
  tgCpu = 80;
  tgMemory = 80;
  tgLang = 'en-US';
  twoFactorEnable = false;
  twoFactorToken = '';
  xrayTemplateConfig = '';
  happLinkEnable = false;
  subEnable = true;
  subJsonEnable = false;
  subJsonAutoDetect = false;
  subJsonAlwaysArray = false;
  subJsonUserAgentRegex = '';
  subClashAutoDetect = false;
  subClashUserAgentRegex = '';
  subTitle = '';
  subSupportUrl = '';
  subProfileMode: SubProfileMode = 'none';
  subProfileUrl = '';
  subAnnounce = '';
  subEnableRouting = false;
  subRoutingRules = '';
  subIncyEnableRouting = false;
  subIncyRoutingRules = '';
  subListen = '';
  subPort = 2096;
  subPath = '/sub/';
  subJsonPath = '/json/';
  subClashEnable = false;
  subPageEnable = true;
  subClashPath = '/clash/';
  subDomain = '';
  externalTrafficInformEnable = false;
  externalTrafficInformInterval = 5;
  externalTrafficInformURI = '';
  restartXrayOnClientDisable = true;
  restartXrayOnClientDepleted = true;
  nodeTrafficFetchTimeout = 4;
  postgresAutoMaintenanceEnabled = false;
  postgresAutoMaintenanceTime = '03:00';
  postgresAutoMaintenanceStatus = 'disabled';
  mcpEnable = false;
  subCertFile = '';
  subKeyFile = '';
  externalSubUserAgent = 'v2rayNG/1.8.5';
  subUpdates = 12;
  subRateLimitEnable = false;
  subRateLimit = 60;
  subLeakAlertEnable = false;
  subLeakAlertMaxIPs = 5;
  subLeakAlertWindowHours = 24;
  subEncrypt = true;
  subURI = '';
  subJsonURI = '';
  subClashURI = '';
  subClashEnableRouting = false;
  subClashRules = '';
  subClashRemoteDNS = false;
  subClashAutoGroup = true;
  subClashAutoGroupType: SubClashAutoGroupType = 'url-test';
  subClashAutoGroupUrl = 'http://www.gstatic.com/generate_204';
  subClashAutoGroupInterval = 300;
  subClashAutoGroupTolerance = 50;
  subLocalDirect = '';
  subLocalDirectProxy = '';
  subLocalDirectAwg = false;
  subJsonMux = '';
  subJsonRules = '';
  subJsonDomainStrategy = 'AsIs';
  subJsonRoutingRules = '';
  subJsonDns = '';
  subJsonFinalMask = '';
  subJsonObservatory = '';
  subThemeDir = '';
  subHideSettings = false;
  subHappAutoDetect = false;
  subHappProviderId = '';
  subHappNewUrl = '';
  subHappFallbackUrl = '';
  subHappSubInfoColor = 'blue';
  subHappSubInfoText = '';
  subHappSubInfoButtonText = '';
  subHappSubInfoButtonLink = '';
  subHappSubExpire = false;
  subHappSubExpireButtonLink = '';
  subHappNotificationExpire = false;
  subHappNoLimit = false;
  subHappAlwaysHwid = false;
  subHappTunMode = '';
  subHappTunType = '';
  subHappExcludeRoutes = '';
  subHappExcludeApns = false;
  subHappColorProfile = '';
  subHappPingType = '';
  subHappProxyPingMode = '';
  subHappAutoConnect = false;
  subHappAutoConnectType = 'lowestdelay';
  subHappPerAppMode = 'off';
  subHappPerAppList = '';
  subHappLocalProxyAuth = 'auto';

  subIncyAppAutoDetect = false;
  subIncyProfileDescription = '';
  subIncySortOrder = '';
  subIncySupportEmail = '';
  subIncyAnnounceUrl = '';
  subIncyPremiumUrl = '';
  subIncyBannerText = '';
  subIncyBannerButtonText = '';
  subIncyBannerButtonUrl = '';
  subIncyBannerBgColor = '';
  subIncyBannerButtonColor = '';
  subIncyHideUrl = '';
  subIncyHideCheck = '';
  subIncyNoLimitEnabled = '';
  subIncyPerAppEnable = '';
  subIncyPerAppMode = '';
  subIncyPerAppList = '';
  subIncyFragmentationEnable = '';
  subIncyFragmentLength = '';
  subIncyFragmentInterval = '';
  subIncyFragmentPackets = '';
  subIncyNoisesEnable = '';
  subIncyNoisesType = '';
  subIncyNoisesPacket = '';
  subIncyNoisesDelay = '';
  subIncyResolveEnable = '';
  subIncyResolveDnsDomain = '';
  subIncyResolveDnsIp = '';

  timeLocation = 'Local';

  ldapEnable = false;
  ldapHost = '';
  ldapPort = 389;
  ldapUseTLS = false;
  ldapInsecureSkipVerify = false;
  ldapBindDN = '';
  ldapPassword = '';
  ldapBaseDN = '';
  ldapUserFilter = '(objectClass=person)';
  ldapUserAttr = 'mail';
  ldapVlessField = 'vless_enabled';
  ldapSyncCron = '@every 1m';
  ldapFlagField = '';
  ldapTruthyValues = 'true,1,yes,on';
  ldapInvertFlag = false;
  ldapInboundTags = '';
  ldapAutoCreate = false;
  ldapAutoDelete = false;
  ldapDefaultTotalGB = 0;
  ldapDefaultExpiryDays = 0;
  ldapDefaultLimitIP = 0;
  tgEnabledEvents =
    'login.attempt,cpu.high,xray.down,xray.flapping,process.memory,disk.high,cert.expiring,backup.failed,node.traffic,sub.leak';
  smtpEnable = false;
  smtpHost = '';
  smtpPort = 587;
  smtpUsername = '';
  smtpPassword = '';
  smtpFrom = '';
  smtpFromName = '';
  smtpTo = '';
  smtpEncryptionType = 'starttls';
  smtpEnabledEvents = 'login.attempt,cpu.high';
  smtpCpu = 80;
  smtpMemory = 80;
  outboundDownThreshold = 3;
  nodeDownThreshold = 1;
  nodeSilenceMinutes = 30;
  clientTrafficAlertMB = 5000;
  clientTrafficAlertMinutes = 30;
  hasTgBotToken = false;
  hasTwoFactorToken = false;
  hasLdapPassword = false;
  hasApiToken = false;
  hasWarpSecret = false;
  hasNordSecret = false;
  hasSmtpPassword = false;
  clearTgBotToken = false;
  clearLdapPassword = false;
  clearSmtpPassword = false;
  discordBotEnable = false;
  discordBotToken = '';
  discordChannelId = '';
  discordAdminIds = '';
  discordRunTime = '@daily';
  discordBotBackup = false;
  discordCpu = 80;
  discordMemory = 80;
  discordLang = 'en-US';
  discordEnabledEvents = 'login.attempt,cpu.high';
  hasDiscordBotToken = false;
  clearDiscordBotToken = false;
  backupEnable = false;
  backupSchedule = '@daily';
  backupKeep = 14;
  backupAgeRecipients = '';
  backupTelegram = false;
  alertXrayRestarts = 3;
  alertXrayRestartWindow = 10;
  alertMemory = 90;
  alertDisk = 90;
  alertCertDays = 7;
  alertRemindHours = 6;
  subLeakNetworks = 6;
  subLeakWindowHours = 24;
  connLogEnable = false;
  connLogRetentionDays = 30;
  connLogMaxSizeMB = 2048;
  connLogDestination = 'full';
  connLogSource = 'full';
  auditLogRetentionDays = 90;
  wechatEnable = false;
  wechatMode: WechatMode = 'wecom';
  wechatWebhookURL = '';
  hasWechatWebhookURL = false;
  clearWechatWebhookURL = false;
  wechatToken = '';
  hasWechatToken = false;
  clearWechatToken = false;
  wechatLang = 'en-US';
  wechatReportEnable = false;
  wechatRunTime = '@daily';
  wechatEnabledEvents = 'login.attempt,cpu.high';
  wechatCpu = 80;
  wechatMemory = 80;

  constructor(data?: unknown) {
    if (data != null) {
      ObjectUtil.cloneProps(this, data);
    }
    // Legacy settings with a custom URL retain it until an explicit mode is saved.
    if (
      typeof data === 'object' &&
      data !== null &&
      (!('subProfileMode' in data) || data.subProfileMode === undefined) &&
      this.subProfileUrl.trim() !== ''
    ) {
      this.subProfileMode = 'custom';
    }
    const cpu = Math.round(Number(this.tgCpu));
    this.tgCpu = Number.isFinite(cpu) ? Math.min(100, Math.max(0, cpu)) : 80;
    const threshold = Math.round(Number(this.outboundDownThreshold));
    this.outboundDownThreshold = Number.isFinite(threshold)
      ? Math.min(100, Math.max(1, threshold))
      : 3;
    const nodeThreshold = Math.round(Number(this.nodeDownThreshold));
    this.nodeDownThreshold = Number.isFinite(nodeThreshold)
      ? Math.min(100, Math.max(1, nodeThreshold))
      : 1;
  }

  equals(other: AllSetting): boolean {
    return ObjectUtil.equals(this, other);
  }
}
