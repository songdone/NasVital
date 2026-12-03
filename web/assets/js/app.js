// NasVital / EmmcGuard 实时监控仪表盘前端
(function () {
  "use strict";

  const nativeFetch = window.fetch.bind(window);
  let onUnauthorizedApi = null;
  function fetch(input, init) {
    return nativeFetch(input, init).then((res) => {
      const url = typeof input === "string" ? input : (input && input.url) || "";
      const isPublicAuthUrl = /\/api\/auth\/(status|setup|login|logout)(?:[?#]|$)/.test(url);
      if (res.status === 401 && url.includes("/api/") && !isPublicAuthUrl && typeof onUnauthorizedApi === "function") {
        res.clone().json()
          .then((body) => onUnauthorizedApi(Boolean(body && body.needs_setup), Boolean(body && body.reset_triggered)))
          .catch(() => onUnauthorizedApi(false, false));
      }
      return res;
    });
  }

  const LEVEL_LABEL = {
    ok: "状态正常",
    warn: "需要关注",
    crit: "高危告警",
    unknown: "暂无数据",
  };

  const EOL_SHORT = {
    ok: "正常",
    warn: "关注",
    crit: "高危",
    unknown: "无数据",
  };

  const PRE_EOL_LABEL = {
    0: "未定义",
    1: "正常 (备用块充足)",
    2: "预警 (备用块 80~90%)",
    3: "紧急 (备用块 ≥90%)",
  };

  const CAT_VARS = [
    "var(--cat-1)",
    "var(--cat-2)",
    "var(--cat-3)",
    "var(--cat-4)",
    "var(--cat-5)",
    "var(--cat-6)",
    "var(--cat-7)",
  ];

  const DONATE_IMG = {
    wechat: { src: "assets/img/donation/wechat-6uos.jpg", alt: "微信赞赏二维码" },
    alipay: { src: "assets/img/donation/alipay-6uos.jpg", alt: "支付宝赞赏二维码" },
  };

  const els = {
    connPill: document.getElementById("connPill"),
    connText: document.getElementById("connText"),
    connBanner: document.getElementById("connBanner"),
    connBannerText: document.getElementById("connBannerText"),
    connRetryBtn: document.getElementById("connRetryBtn"),
    liveToggleBtn: document.getElementById("liveToggleBtn"),
    refreshSelect: document.getElementById("refreshSelect"),
    refreshFace: document.getElementById("refreshFace"),
    scanBtn: document.getElementById("scanBtn"),
    reportBtn: document.getElementById("reportBtn"),
    settingsBtn: document.getElementById("settingsBtn"),
    themeBtn: document.getElementById("themeBtn"),
    themePanel: document.getElementById("themePanel"),
    navScroller: document.getElementById("navScroller"),
    sectionNav: document.getElementById("sectionNav"),
    lastTickTime: document.getElementById("lastTickTime"),
    headerVerBadge: document.getElementById("headerVerBadge"),

    cockpitTitleText: document.getElementById("cockpitTitleText"),
    cockpitModeBadge: document.getElementById("cockpitModeBadge"),
    devicePills: document.getElementById("devicePills"),
    fleetSummaryPill: document.getElementById("fleetSummaryPill"),

    lifespanPanelTitle: document.getElementById("lifespanPanelTitle"),
    enduranceWrap: document.getElementById("enduranceWrap"),
    smartCalibBadge: document.getElementById("smartCalibBadge"),
    enduranceSelect: document.getElementById("enduranceSelect"),
    enduranceFace: document.getElementById("enduranceFace"),
    lifespanDevTag: document.getElementById("lifespanDevTag"),
    lifespanRingHost: document.getElementById("lifespanRingHost"),
    lifespanBasisKicker: document.getElementById("lifespanBasisKicker"),
    lifespanRemainTime: document.getElementById("lifespanRemainTime"),
    lifespanAdjustBadge: document.getElementById("lifespanAdjustBadge"),
    lifespanInstantHint: document.getElementById("lifespanInstantHint"),
    lifespanRateLabel: document.getElementById("lifespanRateLabel"),
    lifespanRateVal: document.getElementById("lifespanRateVal"),
    lifespanTodayLabel: document.getElementById("lifespanTodayLabel"),
    lifespanInstantVs24h: document.getElementById("lifespanInstantVs24h"),
    lifespanBudgetLabel: document.getElementById("lifespanBudgetLabel"),
    lifespanBudgetVal: document.getElementById("lifespanBudgetVal"),
    lifespanBudgetBox: document.getElementById("lifespanBudgetBox"),
    lifespanBudgetTitle: document.getElementById("lifespanBudgetTitle"),
    lifespanBudgetTotal: document.getElementById("lifespanBudgetTotal"),
    lifespanBudgetRail: document.getElementById("lifespanBudgetRail"),
    lifespanBudgetFill: document.getElementById("lifespanBudgetFill"),
    lifespanBudgetUsed: document.getElementById("lifespanBudgetUsed"),
    lifespanBudgetRemain: document.getElementById("lifespanBudgetRemain"),
    lifespanFootNote: document.getElementById("lifespanFootNote"),
    calmContextBanner: document.getElementById("calmContextBanner"),
    calmContextTitleText: document.getElementById("calmContextTitleText"),
    calmPoint1Title: document.getElementById("calmPoint1Title"),
    calmPoint1Text: document.getElementById("calmPoint1Text"),
    calmPoint2Title: document.getElementById("calmPoint2Title"),
    calmPoint2Text: document.getElementById("calmPoint2Text"),
    calmPoint3Title: document.getElementById("calmPoint3Title"),
    calmPoint3Text: document.getElementById("calmPoint3Text"),

    regDiagPanel: document.getElementById("regDiagPanel"),
    regDiagTitle: document.getElementById("regDiagTitle"),
    regDiagSub: document.getElementById("regDiagSub"),
    regDiagBadge: document.getElementById("regDiagBadge"),
    regWearHost: document.getElementById("regWearHost"),
    regEolHost: document.getElementById("regEolHost"),
    cockpitTip: document.getElementById("cockpitTip"),

    statWrite24Title: document.getElementById("statWrite24Title"),
    statWriteRateHint: document.getElementById("statWriteRateHint"),
    statWrite24Val: document.getElementById("statWrite24Val"),
    statWrite24Unit: document.getElementById("statWrite24Unit"),
    statWriteSpark: document.getElementById("statWriteSpark"),
    statDwpdBadge: document.getElementById("statDwpdBadge"),
    statDwpdVal: document.getElementById("statDwpdVal"),
    statDwpdSub: document.getElementById("statDwpdSub"),

    bpsWindowBadge: document.getElementById("bpsWindowBadge"),
    bpsChartHost: document.getElementById("bpsChartHost"),
    bpsLegendHost: document.getElementById("bpsLegendHost"),
    bpsTableBtn: document.getElementById("bpsTableBtn"),
    bpsTableWrap: document.getElementById("bpsTableWrap"),

    iopsWindowBadge: document.getElementById("iopsWindowBadge"),
    iopsChartHost: document.getElementById("iopsChartHost"),
    iopsLegendHost: document.getElementById("iopsLegendHost"),
    iopsTableBtn: document.getElementById("iopsTableBtn"),
    iopsTableWrap: document.getElementById("iopsTableWrap"),

    partTopHint: document.getElementById("partTopHint"),
    partCompareHost: document.getElementById("partCompareHost"),
    partMode24hBtn: document.querySelector('[data-part-mode="24h"]'),

    dailyIoTitle: document.getElementById("dailyIoTitle"),
    dailyIoBadge: document.getElementById("dailyIoBadge"),
    dailyIoDeviceSelect: document.getElementById("dailyIoDeviceSelect"),
    dailyIoAvgPill: document.getElementById("dailyIoAvgPill"),
    dailyIoTableBtn: document.getElementById("dailyIoTableBtn"),
    dailyIoChartHost: document.getElementById("dailyIoChartHost"),
    dailyIoFoot: document.getElementById("dailyIoFoot"),
    dailyIoTableWrap: document.getElementById("dailyIoTableWrap"),

    writersBadge: document.getElementById("writersBadge"),
    writersTargetSysLabel: document.getElementById("writersTargetSysLabel"),
    writersCntSys: document.getElementById("writersCntSys"),
    writersCntData: document.getElementById("writersCntData"),
    writersCntAll: document.getElementById("writersCntAll"),
    writersSubHint: document.getElementById("writersSubHint"),
    writersListHost: document.getElementById("writersListHost"),

    wearChartTitle: document.getElementById("wearChartTitle"),
    wearWindowBadge: document.getElementById("wearWindowBadge"),
    wearChartHost: document.getElementById("wearChartHost"),
    wearLegendHost: document.getElementById("wearLegendHost"),
    wearTableBtn: document.getElementById("wearTableBtn"),
    wearTableWrap: document.getElementById("wearTableWrap"),

    diagCardTitle: document.getElementById("diagCardTitle"),
    diagBadge: document.getElementById("diagBadge"),
    diagBody: document.getElementById("diagBody"),

    sysUptimePill: document.getElementById("sysUptimePill"),
    sysLoadAvgPill: document.getElementById("sysLoadAvgPill"),
    sysCpuCoresHint: document.getElementById("sysCpuCoresHint"),
    sysCpuVal: document.getElementById("sysCpuVal"),
    sysCpuBarFill: document.getElementById("sysCpuBarFill"),
    sysCpuBreakSub: document.getElementById("sysCpuBreakSub"),
    sysMemTotalHint: document.getElementById("sysMemTotalHint"),
    sysMemVal: document.getElementById("sysMemVal"),
    sysMemBarFill: document.getElementById("sysMemBarFill"),
    sysMemDetailSub: document.getElementById("sysMemDetailSub"),
    sysProcsHint: document.getElementById("sysProcsHint"),
    sysLoadVal: document.getElementById("sysLoadVal"),
    sysLoadBarFill: document.getElementById("sysLoadBarFill"),
    sysLoadSub: document.getElementById("sysLoadSub"),
    sysNicHint: document.getElementById("sysNicHint"),
    sysNetRxVal: document.getElementById("sysNetRxVal"),
    sysNetTxVal: document.getElementById("sysNetTxVal"),
    sysTempSummarySub: document.getElementById("sysTempSummarySub"),
    sysLoadWindowBadge: document.getElementById("sysLoadWindowBadge"),
    sysLoadChartHost: document.getElementById("sysLoadChartHost"),
    sysLoadLegendHost: document.getElementById("sysLoadLegendHost"),
    sysLoadTableBtn: document.getElementById("sysLoadTableBtn"),
    sysLoadTableWrap: document.getElementById("sysLoadTableWrap"),
    sysNetWindowBadge: document.getElementById("sysNetWindowBadge"),
    sysNetChartHost: document.getElementById("sysNetChartHost"),
    sysNetLegendHost: document.getElementById("sysNetLegendHost"),
    sysNetTableBtn: document.getElementById("sysNetTableBtn"),
    sysNetTableWrap: document.getElementById("sysNetTableWrap"),
    sysThermalFanGrid: document.getElementById("sysThermalFanGrid"),
    sysTempCountBadge: document.getElementById("sysTempCountBadge"),
    sysTempExpandBtn: document.getElementById("sysTempExpandBtn"),
    sysTempBadge: document.getElementById("sysTempBadge"),
    sysTempBody: document.getElementById("sysTempBody"),
    sysTempFoldBar: document.getElementById("sysTempFoldBar"),
    sysFanModeBadge: document.getElementById("sysFanModeBadge"),
    sysFanBadge: document.getElementById("sysFanBadge"),
    sysFansBody: document.getElementById("sysFansBody"),

    diskSummaryPills: document.getElementById("diskSummaryPills"),
    disksHealthGrid: document.getElementById("disksHealthGrid"),

    trendSummaryPills: document.getElementById("trendSummaryPills"),
    heatmapContainer: document.getElementById("heatmapContainer"),
    monthlyChartTitle: document.getElementById("monthlyChartTitle"),
    monthlyChart: document.getElementById("monthlyChart"),
    monthlyTableToggle: document.getElementById("monthlyTableToggle"),
    monthlyTableWrap: document.getElementById("monthlyTableWrap"),
    eventScopeAll: document.getElementById("eventScopeAll"),
    eventScopeCurrent: document.getElementById("eventScopeCurrent"),
    eventList: document.getElementById("eventList"),

    verText: document.getElementById("verText"),
    lastScan: document.getElementById("lastScan"),
    consentFooterBtn: document.getElementById("consentFooterBtn"),
    donateFab: document.getElementById("donateFab"),
    donateFooterBtn: document.getElementById("donateFooterBtn"),
    donateModal: document.getElementById("donateModal"),
    donateQr: document.getElementById("donateQr"),
    consentModal: document.getElementById("consentModal"),
    consentCloseForm: document.getElementById("consentCloseForm"),
    consentStatusPill: document.getElementById("consentStatusPill"),
    consentAgreeCheck: document.getElementById("consentAgreeCheck"),
    consentErrorMsg: document.getElementById("consentErrorMsg"),
    consentConfirmBtn: document.getElementById("consentConfirmBtn"),
    settingsModal: document.getElementById("settingsModal"),
    settingsForm: document.getElementById("settingsForm"),
    settingsTabs: document.getElementById("settingsTabs"),
    settingsActionsRow: document.getElementById("settingsActionsRow"),
    authGate: document.getElementById("authGate"),
    authCard: document.getElementById("authCard"),
    authVerBadge: document.getElementById("authVerBadge"),
    authMotionToggleBtn: document.getElementById("authMotionToggleBtn"),
    authMotionToggleText: document.getElementById("authMotionToggleText"),
    authThemeToggleBtn: document.getElementById("authThemeToggleBtn"),
    authThemeToggleText: document.getElementById("authThemeToggleText"),
    authPaneSetup: document.getElementById("authPaneSetup"),
    authPaneLogin: document.getElementById("authPaneLogin"),
    authPaneForgot: document.getElementById("authPaneForgot"),
    setupResetPill: document.getElementById("setupResetPill"),
    authSetupForm: document.getElementById("authSetupForm"),
    setupUsername: document.getElementById("setupUsername"),
    setupPassword: document.getElementById("setupPassword"),
    setupPwMeter: document.getElementById("setupPwMeter"),
    setupPwMeterText: document.getElementById("setupPwMeterText"),
    setupRemember: document.getElementById("setupRemember"),
    setupError: document.getElementById("setupError"),
    setupSubmitBtn: document.getElementById("setupSubmitBtn"),
    authLoginForm: document.getElementById("authLoginForm"),
    loginUsername: document.getElementById("loginUsername"),
    loginPassword: document.getElementById("loginPassword"),
    loginRemember: document.getElementById("loginRemember"),
    loginError: document.getElementById("loginError"),
    loginSubmitBtn: document.getElementById("loginSubmitBtn"),
    authGoForgotBtn: document.getElementById("authGoForgotBtn"),
    authBackLoginBtn: document.getElementById("authBackLoginBtn"),
    forgotCheckBtn: document.getElementById("forgotCheckBtn"),
    forgotCheckMsg: document.getElementById("forgotCheckMsg"),
    logoutBtn: document.getElementById("logoutBtn"),
    authSettingStatePill: document.getElementById("authSettingStatePill"),
    setAuthEnabled: document.getElementById("setAuthEnabled"),
    authSettingToolbar: document.getElementById("authSettingToolbar"),
    authSettingUserMeta: document.getElementById("authSettingUserMeta"),
    authRevokeAllBtn: document.getElementById("authRevokeAllBtn"),
    authEditCredsBtn: document.getElementById("authEditCredsBtn"),
    authAuditBox: document.getElementById("authAuditBox"),
    authAuditSummary: document.getElementById("authAuditSummary"),
    authAuditList: document.getElementById("authAuditList"),
    authSettingDrawer: document.getElementById("authSettingDrawer"),
    authDrawerNote: document.getElementById("authDrawerNote"),
    authCurPwRow: document.getElementById("authCurPwRow"),
    setAuthCurPw: document.getElementById("setAuthCurPw"),
    authNewCredsRow: document.getElementById("authNewCredsRow"),
    setAuthNewUser: document.getElementById("setAuthNewUser"),
    setAuthNewPw: document.getElementById("setAuthNewPw"),
    authConfigStatus: document.getElementById("authConfigStatus"),
    authCancelEditBtn: document.getElementById("authCancelEditBtn"),
    authSaveBtn: document.getElementById("authSaveBtn"),
    setShowLifespan: document.getElementById("setShowLifespan"),
    setEnduranceRow: document.getElementById("setEnduranceRow"),
    setEnduranceHint: document.getElementById("setEnduranceHint"),
    setEndurance: document.getElementById("setEndurance"),
    lifespanConfirmModal: document.getElementById("lifespanConfirmModal"),
    lifespanConfirmCancelBtn: document.getElementById("lifespanConfirmCancelBtn"),
    lifespanConfirmOkBtn: document.getElementById("lifespanConfirmOkBtn"),
    setSpikeMult: document.getElementById("setSpikeMult"),
    setDailyWarnGB: document.getElementById("setDailyWarnGB"),
    setTempHDD: document.getElementById("setTempHDD"),
    setTempNVMe: document.getElementById("setTempNVMe"),
    setStandby: document.getElementById("setStandby"),
    setSkipUSBSmart: document.getElementById("setSkipUSBSmart"),
    setSmartExcludeDisks: document.getElementById("setSmartExcludeDisks"),
    setRetentionDays: document.getElementById("setRetentionDays"),
    setFlushMin: document.getElementById("setFlushMin"),
    setIdlePowerSave: document.getElementById("setIdlePowerSave"),
    setEnableProcessIO: document.getElementById("setEnableProcessIO"),
    setQuietAccessLog: document.getElementById("setQuietAccessLog"),
    setMaskHost: document.getElementById("setMaskHost"),
    setMaskModel: document.getElementById("setMaskModel"),
    runtimeDiagStats: document.getElementById("runtimeDiagStats"),
    pruneNowBtn: document.getElementById("pruneNowBtn"),
    settingsStatus: document.getElementById("settingsStatus"),
    settingsResetBtn: document.getElementById("settingsResetBtn"),
    settingsSaveBtn: document.getElementById("settingsSaveBtn"),
    reportModal: document.getElementById("reportModal"),
    reportPosterPane: document.getElementById("reportPosterPane"),
    reportTextPane: document.getElementById("reportTextPane"),
    posterThemeGroup: document.getElementById("posterThemeGroup"),
    reportMaskHostCheck: document.getElementById("reportMaskHostCheck"),
    reportMaskModelCheck: document.getElementById("reportMaskModelCheck"),
    reportPosterCanvas: document.getElementById("reportPosterCanvas"),
    posterFeedback: document.getElementById("posterFeedback"),
    copyPosterImgBtn: document.getElementById("copyPosterImgBtn"),
    downloadPosterPngBtn: document.getElementById("downloadPosterPngBtn"),
    reportMarkdownCode: document.getElementById("reportMarkdownCode"),
    textCopyFeedback: document.getElementById("textCopyFeedback"),
    downloadReportJsonBtn: document.getElementById("downloadReportJsonBtn"),
    downloadReportMdBtn: document.getElementById("downloadReportMdBtn"),
    copyReportMdBtn: document.getElementById("copyReportMdBtn"),
    chartTooltip: document.getElementById("chartTooltip"),
  };

  const state = {
    liveEnabled: true,
    refreshMs: 5000,
    enduranceFactor: 1000,
    settings: {
      show_lifespan_estimate: false,
      endurance_factor: 1000,
      temp_warn_hdd: 52,
      temp_warn_nvme: 65,
      spike_multiplier: 2.5,
      daily_write_warn_gb: 20,
      respect_standby: true,
      skip_usb_smart: true,
      smart_exclude_disks: [],
      retention_days: 180,
      flush_interval_min: 5,
      idle_power_save: true,
      enable_process_io: true,
      quiet_access_log: true,
      report_mask_hostname: true,
      report_mask_model_tail: true,
    },
    auth: {
      initialized: false,
      enabled: false,
      has_password: false,
      authenticated: false,
      username: "",
      audit_log: [],
      recent_fail_24h: 0,
      client_is_local: true,
      bootedDashboard: false,
      cooldownTimer: null,
      editingMode: "",
    },
    liveTimer: null,
    overall: "unknown",
    generatedAt: null,
    devices: [],
    diskIO: [],
    dailyIO: null,
    dailyIoDays: 30,
    dailyIoDevice: "",
    writers: null,
    writersPeriod: "live",
    writersTarget: "sysdisk",
    writersReqSeq: 0,
    writersLastHtml: "",
    writersLastViewKey: "",
    writersLastStructKey: "",
    dailyIoReqSeq: 0,
    eventsReqSeq: 0,
    reportReqSeq: 0,
    healthReqSeq: 0,
    diskIoReqSeq: 0,
    systemReqSeq: 0,
    settingsReqSeq: 0,
    inFlight: { health: false, io: false, system: false },
    reportAbort: null,
    system: null,
    smartRefreshTimers: [],
    lifespanCountdownTimer: null,
    lifespanCountdownLeft: 0,
    lastHistoryData: { samples: [], daily: [], monthly: [] },
    lastEvents: [],
    currentDevice: null,
    wearDays: 90,
    partCompareMode: "24h",
    diskFilter: "all",
    eventScope: "all",
    bpsTableOpen: false,
    iopsTableOpen: false,
    dailyIoTableOpen: false,
    wearTableOpen: false,
    sysLoadTableOpen: false,
    sysNetTableOpen: false,
    thermalExpanded: false,
    monthlyTableOpen: false,
    reportTab: "poster",
    posterTheme: "obsidian",
    reportData: null,
    consentAccepted: false,
    consentAcceptedAt: "",
    consentMandatory: false,
    consentCountdownTimer: null,
    consentCountdownLeft: 0,
    consentSubmitting: false,
    isolatedSeries: { bps: null, iops: null, wear: null, sysload: null, sysnet: null },
    activeHoverChart: null,
    historyAbort: null,
    lastFetch: { health: 0, io: 0, system: 0, writers: 0, history: 0, events: 0 },
  };

  // ---------- 基础格式化工具 ----------

  function safeLevel(level) {
    return level === "ok" || level === "warn" || level === "crit" ? level : "unknown";
  }

  function escapeHtml(s) {
    if (s == null) return "";
    return String(s).replace(/[&<>"']/g, (c) => ({
      "&": "&amp;",
      "<": "&lt;",
      ">": "&gt;",
      '"': "&quot;",
      "'": "&#39;",
    }[c]));
  }

  function pad2(n) {
    return n < 10 ? "0" + n : String(n);
  }

  function fmtDateTime(iso) {
    if (!iso) return "—";
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return String(iso);
    return (
      d.getFullYear() + "-" + pad2(d.getMonth() + 1) + "-" + pad2(d.getDate()) + " " +
      pad2(d.getHours()) + ":" + pad2(d.getMinutes()) + ":" + pad2(d.getSeconds())
    );
  }

  function fmtShortDate(iso) {
    if (!iso) return "";
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return "";
    return pad2(d.getMonth() + 1) + "-" + pad2(d.getDate());
  }

  function fmtClock(iso) {
    if (!iso) return "";
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return "";
    return pad2(d.getHours()) + ":" + pad2(d.getMinutes()) + ":" + pad2(d.getSeconds());
  }

  function fmtNowClock() {
    const d = new Date();
    return pad2(d.getHours()) + ":" + pad2(d.getMinutes()) + ":" + pad2(d.getSeconds());
  }

  function fmtBytesPerSec(v) {
    if (v == null || Number.isNaN(v)) return "—";
    if (v >= 1e9) return (v / 1e9).toFixed(2) + " GB/s";
    if (v >= 1e6) return (v / 1e6).toFixed(2) + " MB/s";
    if (v >= 1e3) return (v / 1e3).toFixed(1) + " KB/s";
    return v.toFixed(1).replace(/\.0$/, "") + " B/s";
  }

  // 统一使用直观日常单位（KB / MB / GB / TB），避免 MiB / GiB 混用造成普通用户困惑
  function fmtBytesParts(bytes) {
    if (bytes == null || Number.isNaN(bytes)) return { num: "—", unit: "" };
    if (bytes <= 0) return { num: "0", unit: "B" };
    if (bytes >= 1e12) return { num: (bytes / 1e12).toFixed(2), unit: "TB" };
    if (bytes >= 1e9) return { num: (bytes / 1e9).toFixed(2), unit: "GB" };
    if (bytes >= 1e6) return { num: (bytes / 1e6).toFixed(1), unit: "MB" };
    if (bytes >= 1e3) return { num: (bytes / 1e3).toFixed(1), unit: "KB" };
    return { num: String(Math.round(bytes)), unit: "B" };
  }

  function fmtMiBParts(v) {
    if (v == null || Number.isNaN(v)) return { num: "—", unit: "" };
    return fmtBytesParts(v * 1024 * 1024);
  }

  function fmtMiB(v) {
    const p = fmtMiBParts(v);
    return p.unit ? p.num + " " + p.unit : p.num;
  }

  function fmtIops(v) {
    if (v == null || Number.isNaN(v)) return "—";
    return v.toFixed(1) + " 次/秒";
  }

  function fmtHoursAsAge(hours) {
    if (!hours || hours <= 0) return "—";
    if (hours < 24) return Math.round(hours) + " 小时";
    const days = Math.floor(hours / 24);
    if (days < 30) return days + " 天";
    let years = Math.floor(days / 365);
    let months = Math.floor((days % 365) / 30);
    if (months >= 12) {
      years += 1;
      months = 0;
    }
    if (years === 0) return months + " 个月";
    if (months === 0) return years + " 年";
    return years + " 年 " + months + " 个月";
  }

  function levelRank(l) {
    return { unknown: 0, ok: 1, warn: 2, crit: 3 }[l] || 0;
  }

  function typLevel(v) {
    if (v == null || v <= 0 || v > 11) return "unknown";
    if (v >= 9) return "warn";
    return "ok";
  }

  function typLabel(v) {
    if (v == null || v < 0) return "不支持";
    if (v === 0) return "暂无数据";
    if (v === 11) return "第 11 档 · 超出标称";
    if (v > 11) return "保留值 (0x" + Number(v).toString(16).padStart(2, "0") + ")";
    return "第 " + v + " 档 · " + (v - 1) * 10 + "%~" + v * 10 + "%";
  }

  function typShort(v) {
    if (v == null || v < 0) return "不支持";
    if (v === 0) return "无数据";
    if (v === 11) return "超出标称(11档)";
    if (v > 11) return "保留值(0x" + Number(v).toString(16).padStart(2, "0") + ")";
    return v + "档 (" + (v - 1) * 10 + "~" + v * 10 + "%)";
  }

  function typWidth(v) {
    if (v == null || v < 1 || v > 11) return 0;
    return (v / 11) * 100;
  }

  function levelIconSvg(level) {
    const lvl = safeLevel(level);
    if (lvl === "ok") {
      return '<svg class="i sm" viewBox="0 0 24 24"><path d="M20 6 9 17l-5-5"/></svg>';
    }
    if (lvl === "warn") {
      return '<svg class="i sm" viewBox="0 0 24 24"><path d="M12 9v4M12 17h.01"/><path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0Z"/></svg>';
    }
    if (lvl === "crit") {
      return '<svg class="i sm" viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/><path d="M15 9l-6 6M9 9l6 6"/></svg>';
    }
    return '<svg class="i sm" viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/><path d="M12 12v.01"/></svg>';
  }

  function dwpdClass(v) {
    if (v == null) return "unknown";
    if (v >= 1) return "crit";
    if (v >= 0.3) return "warn";
    return "ok";
  }

  function copyText(text, btnEl) {
    const done = () => {
      if (!btnEl) return;
      if (!btnEl.dataset.origLabel) btnEl.dataset.origLabel = btnEl.textContent;
      if (btnEl._copyTimer) clearTimeout(btnEl._copyTimer);
      btnEl.textContent = "已复制";
      btnEl._copyTimer = setTimeout(() => {
        btnEl.textContent = btnEl.dataset.origLabel || "复制";
        btnEl._copyTimer = null;
      }, 1600);
    };
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(done).catch(() => fallbackCopy(text, done));
    } else {
      fallbackCopy(text, done);
    }
  }

  function fallbackCopy(text, done) {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand("copy"); } catch (e) {}
    ta.remove();
    done();
  }

  function markTick() {
    if (els.lastTickTime) els.lastTickTime.textContent = fmtNowClock();
  }

  // ---------- Tooltip ----------

  let activeTooltipHost = null;

  function showTooltip(clientX, clientY, html, hostEl) {
    const tt = els.chartTooltip;
    if (!tt) return;
    activeTooltipHost = hostEl || null;
    tt.innerHTML = html;
    tt.hidden = false;

    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const rect = tt.getBoundingClientRect();
    let left = clientX + 14;
    let top = clientY - rect.height - 12;
    if (left + rect.width > vw - 12) left = clientX - rect.width - 14;
    if (left < 12) left = 12;
    if (top < 12) top = clientY + 18;
    if (top + rect.height > vh - 12) top = vh - rect.height - 12;
    tt.style.left = left + "px";
    tt.style.top = top + "px";
  }

  function showTooltipForEl(el, html, hostEl) {
    const r = el.getBoundingClientRect();
    showTooltip(r.left + r.width / 2, r.top, html, hostEl || el.parentElement);
  }

  function hideTooltip() {
    activeTooltipHost = null;
    if (els.chartTooltip) els.chartTooltip.hidden = true;
  }

  function dismissTooltipIfIn(host) {
    if (host && activeTooltipHost && (host === activeTooltipHost || host.contains(activeTooltipHost))) {
      hideTooltip();
    }
  }

  function captureFocusKey(host, attrName) {
    const ae = document.activeElement;
    if (!host || !ae || !host.contains(ae)) return null;
    if (attrName) {
      const val = ae.getAttribute(attrName);
      return val != null ? { attr: attrName, val } : null;
    }
    return ae.id ? { id: ae.id } : null;
  }

  function restoreFocusKey(host, key) {
    if (!host || !key) return;
    let target = null;
    if (key.id) {
      target = document.getElementById(key.id);
    } else if (key.attr) {
      const candidates = host.querySelectorAll("[" + key.attr + "]");
      for (let i = 0; i < candidates.length; i++) {
        if (candidates[i].getAttribute(key.attr) === key.val) {
          target = candidates[i];
          break;
        }
      }
    }
    if (target && typeof target.focus === "function") {
      target.focus({ preventScroll: true });
    }
  }

  function clearActiveChartHover() {
    state.activeHoverChart = null;
    document.querySelectorAll('.svg-chart [data-role="crosshair"]').forEach((ln) => {
      ln.setAttribute("visibility", "hidden");
    });
    document.querySelectorAll('.svg-chart [data-role="focus-dots"]').forEach((g) => {
      g.innerHTML = "";
    });
    hideTooltip();
  }

  window.addEventListener("scroll", clearActiveChartHover, { passive: true });
  document.addEventListener("pointerdown", (e) => {
    const t = e.target;
    if (t && t.closest && (t.closest(".svg-chart") || t.closest("[data-dio-idx]"))) return;
    clearActiveChartHover();
  });

  // ---------- 连接状态与错误横幅 ----------

  function setConn(kind, pillText, bannerText) {
    const safeKind = safeLevel(kind);
    if (els.connPill) els.connPill.className = "status-pill " + safeKind;
    if (els.connText) els.connText.textContent = pillText;
    if (els.connBanner && els.connBannerText) {
      if (bannerText) {
        els.connBannerText.textContent = bannerText;
        els.connBanner.hidden = false;
      } else {
        els.connBanner.hidden = true;
        els.connBannerText.textContent = "";
      }
    }
  }

  // ---------- 主题切换 ----------

  function getTheme() {
    let palette = "gold";
    let modePref = "auto";
    try {
      const p = localStorage.getItem("eg-palette");
      const m = localStorage.getItem("eg-mode-pref");
      if (p === "gold" || p === "mint") palette = p;
      if (m === "dark" || m === "light" || m === "auto") modePref = m;
    } catch (e) {}
    return { palette, modePref };
  }

  function resolveMode(modePref) {
    if (modePref === "auto") {
      return window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
    }
    return modePref;
  }

  function applyTheme(t) {
    document.documentElement.setAttribute("data-palette", t.palette);
    document.documentElement.setAttribute("data-mode", resolveMode(t.modePref));
    try {
      localStorage.setItem("eg-palette", t.palette);
      localStorage.setItem("eg-mode-pref", t.modePref);
    } catch (e) {}
    document.querySelectorAll("[data-set-palette]").forEach((b) => {
      const active = b.getAttribute("data-set-palette") === t.palette;
      b.classList.toggle("active", active);
      b.setAttribute("aria-pressed", String(active));
    });
    document.querySelectorAll("[data-set-mode]").forEach((b) => {
      const active = b.getAttribute("data-set-mode") === t.modePref;
      b.classList.toggle("active", active);
      b.setAttribute("aria-pressed", String(active));
    });
    updateAuthThemeBtnLabel();
  }

  function initTheme() {
    applyTheme(getTheme());

    document.querySelectorAll("[data-set-palette]").forEach((b) => {
      b.addEventListener("click", () => {
        const t = getTheme();
        t.palette = b.getAttribute("data-set-palette");
        applyTheme(t);
      });
    });
    document.querySelectorAll("[data-set-mode]").forEach((b) => {
      b.addEventListener("click", () => {
        const t = getTheme();
        t.modePref = b.getAttribute("data-set-mode");
        applyTheme(t);
      });
    });

    if (window.matchMedia) {
      const mq = window.matchMedia("(prefers-color-scheme: dark)");
      const onChange = () => {
        const t = getTheme();
        if (t.modePref === "auto") applyTheme(t);
      };
      if (mq.addEventListener) mq.addEventListener("change", onChange);
      else if (mq.addListener) mq.addListener(onChange);
    }

    const btn = els.themeBtn;
    const panel = els.themePanel;
    if (!btn || !panel) return;

    const hasNativePopover = "popover" in HTMLElement.prototype;
    if (hasNativePopover) {
      btn.setAttribute("popovertarget", "themePanel");
      panel.addEventListener("toggle", (e) => {
        btn.setAttribute("aria-expanded", String(e.newState === "open"));
      });
    } else {
      panel.removeAttribute("popover");
      const setOpen = (open) => {
        panel.classList.toggle("open", open);
        btn.setAttribute("aria-expanded", String(open));
      };
      btn.addEventListener("click", (e) => {
        e.stopPropagation();
        setOpen(!panel.classList.contains("open"));
      });
      document.addEventListener("click", (e) => {
        if (panel.classList.contains("open") && !panel.contains(e.target) && !btn.contains(e.target)) {
          setOpen(false);
        }
      });
      document.addEventListener("keydown", (e) => {
        if (e.key === "Escape" && panel.classList.contains("open")) {
          setOpen(false);
          btn.focus();
        }
      });
    }
  }

  // ---------- 区块锚点导航（避免滚轮被 scrollIntoView 抢占） ----------

  function initSectionNav() {
    const nav = els.sectionNav;
    if (!nav) return;
    const scroller = els.navScroller;
    const links = Array.from(nav.querySelectorAll(".nav-pill"));
    const setActive = (id, syncHorizontalScroll) => {
      links.forEach((a) => {
        const match = a.getAttribute("data-sec") === id;
        a.classList.toggle("active", match);
        if (match && syncHorizontalScroll && scroller && scroller.scrollWidth > scroller.clientWidth) {
          const left = a.offsetLeft - scroller.scrollLeft;
          const right = left + a.offsetWidth;
          if (left < 0) scroller.scrollLeft += left - 12;
          else if (right > scroller.clientWidth) scroller.scrollLeft += right - scroller.clientWidth + 12;
        }
      });
    };

    links.forEach((a) => {
      a.addEventListener("click", (e) => {
        const id = a.getAttribute("data-sec");
        const target = id ? document.getElementById(id) : null;
        if (!target) return;
        e.preventDefault();
        setActive(id, true);
        const reduced = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
        target.scrollIntoView({ behavior: reduced ? "auto" : "smooth", block: "start" });
      });
    });

    if (typeof IntersectionObserver !== "undefined") {
      const sections = links.map((a) => document.getElementById(a.getAttribute("data-sec"))).filter(Boolean);
      const observer = new IntersectionObserver((entries) => {
        entries.forEach((entry) => {
          if (entry.isIntersecting) setActive(entry.target.id, true);
        });
      }, { rootMargin: "-25% 0px -60% 0px", threshold: 0 });
      sections.forEach((sec) => observer.observe(sec));

      if (scroller && !CSS.supports("animation-timeline", "scroll()") && links.length >= 2) {
        const first = links[0];
        const last = links[links.length - 1];
        const sObs = new IntersectionObserver((entries) => {
          entries.forEach((entry) => {
            if (entry.target === first) scroller.classList.toggle("more-start", entry.intersectionRatio < 1);
            if (entry.target === last) scroller.classList.toggle("more-end", entry.intersectionRatio < 1);
          });
        }, { root: scroller, threshold: 1, rootMargin: "2px" });
        sObs.observe(first);
        sObs.observe(last);
      }
    }
  }

  // ---------- 首次部署同意与免责声明弹窗 ----------

  const CONSENT_WAIT_SEC = 15;

  function clearConsentCountdown() {
    if (state.consentCountdownTimer) {
      clearInterval(state.consentCountdownTimer);
      state.consentCountdownTimer = null;
    }
    state.consentCountdownLeft = 0;
  }

  function syncConsentConfirmBtn() {
    const btn = els.consentConfirmBtn;
    if (!btn) return;
    if (!state.consentMandatory) {
      btn.textContent = "已知晓并返回面板";
      btn.disabled = false;
      btn.removeAttribute("aria-disabled");
      return;
    }
    if (state.consentSubmitting) {
      btn.textContent = "正在记录确认…";
      btn.disabled = true;
      btn.setAttribute("aria-disabled", "true");
      return;
    }
    if (state.consentCountdownLeft > 0) {
      btn.textContent = "请先仔细阅读声明（" + state.consentCountdownLeft + "s）";
      btn.disabled = true;
      btn.setAttribute("aria-disabled", "true");
      return;
    }
    btn.textContent = "同意并进入仪表盘";
    const checked = Boolean(els.consentAgreeCheck && els.consentAgreeCheck.checked);
    btn.disabled = !checked;
    if (checked) btn.removeAttribute("aria-disabled");
    else btn.setAttribute("aria-disabled", "true");
  }

  function startConsentCountdown() {
    clearConsentCountdown();
    state.consentCountdownLeft = CONSENT_WAIT_SEC;
    syncConsentConfirmBtn();
    state.consentCountdownTimer = setInterval(() => {
      state.consentCountdownLeft = Math.max(0, state.consentCountdownLeft - 1);
      if (state.consentCountdownLeft <= 0) {
        clearConsentCountdown();
      }
      syncConsentConfirmBtn();
    }, 1000);
  }

  function openConsentModal(mandatory) {
    const dialog = els.consentModal;
    if (!dialog) return;
    clearConsentCountdown();
    state.consentMandatory = mandatory;
    state.consentSubmitting = false;
    dialog.setAttribute("closedby", mandatory ? "none" : "any");

    if (els.consentCloseForm) els.consentCloseForm.hidden = mandatory;
    if (els.consentErrorMsg) {
      els.consentErrorMsg.hidden = true;
      els.consentErrorMsg.textContent = "";
    }
    if (els.consentStatusPill) {
      if (!mandatory && state.consentAccepted) {
        els.consentStatusPill.className = "status-badge ok";
        els.consentStatusPill.textContent = state.consentAcceptedAt
          ? "已于 " + fmtDateTime(state.consentAcceptedAt) + " 确认"
          : "已确认声明";
      } else {
        els.consentStatusPill.className = "status-badge warn";
        els.consentStatusPill.textContent = "首次部署必读声明";
      }
    }
    if (els.consentAgreeCheck) {
      els.consentAgreeCheck.checked = !mandatory && state.consentAccepted;
    }
    if (mandatory) {
      startConsentCountdown();
    } else {
      syncConsentConfirmBtn();
    }

    if (typeof dialog.showModal === "function") {
      if (!dialog.open) dialog.showModal();
    } else {
      dialog.setAttribute("open", "");
    }
  }

  function initConsentFlow() {
    const dialog = els.consentModal;
    if (!dialog) return;

    dialog.addEventListener("close", () => {
      clearConsentCountdown();
      state.consentSubmitting = false;
    });

    if (els.consentAgreeCheck && els.consentConfirmBtn) {
      els.consentAgreeCheck.addEventListener("change", () => {
        syncConsentConfirmBtn();
        if (els.consentAgreeCheck.checked && els.consentErrorMsg) {
          els.consentErrorMsg.hidden = true;
        }
      });
    }

    const showMandatoryErr = () => {
      if (els.consentErrorMsg) {
        els.consentErrorMsg.textContent = state.consentCountdownLeft > 0
          ? "首次部署使用需仔细阅读声明（剩余 " + state.consentCountdownLeft + "s）并勾选确认。"
          : "首次部署使用需阅读并勾选确认以上免责声明。";
        els.consentErrorMsg.hidden = false;
      }
    };

    dialog.addEventListener("cancel", (e) => {
      if (state.consentMandatory) {
        e.preventDefault();
        showMandatoryErr();
      }
    });

    dialog.addEventListener("keydown", (e) => {
      if (e.key === "Escape" && state.consentMandatory) {
        e.preventDefault();
        showMandatoryErr();
      }
    });

    let consentDownOut = false;
    const consentOutside = (e) => {
      const r = dialog.getBoundingClientRect();
      return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
    };
    dialog.addEventListener("pointerdown", (e) => {
      if (e.target === dialog && state.consentMandatory) {
        showMandatoryErr();
        consentDownOut = false;
        return;
      }
      consentDownOut = !state.consentMandatory && consentOutside(e);
    });
    dialog.addEventListener("pointerup", (e) => {
      if (!state.consentMandatory && !("closedBy" in HTMLDialogElement.prototype) && consentDownOut && consentOutside(e)) {
        if (typeof dialog.close === "function") dialog.close();
        else dialog.removeAttribute("open");
      }
      consentDownOut = false;
    });

    if (els.consentConfirmBtn) {
      els.consentConfirmBtn.addEventListener("click", () => {
        if (!state.consentMandatory) {
          clearConsentCountdown();
          if (typeof dialog.close === "function") dialog.close();
          else dialog.removeAttribute("open");
          return;
        }
        if (state.consentSubmitting) return;
        if (state.consentCountdownLeft > 0) {
          showMandatoryErr();
          return;
        }
        if (!(els.consentAgreeCheck && els.consentAgreeCheck.checked)) {
          if (els.consentErrorMsg) {
            els.consentErrorMsg.textContent = "请先勾选同意上述使用与免责声明。";
            els.consentErrorMsg.hidden = false;
          }
          return;
        }
        state.consentSubmitting = true;
        syncConsentConfirmBtn();
        fetch("/api/consent", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ accepted: true, version: "1" }),
        })
          .then((r) => {
            if (!r.ok) throw new Error("HTTP " + r.status);
            return r.json();
          })
          .then((res) => {
            state.consentSubmitting = false;
            clearConsentCountdown();
            state.consentAccepted = Boolean(res.accepted);
            state.consentAcceptedAt = res.accepted_at || "";
            state.consentMandatory = false;
            if (typeof dialog.close === "function") dialog.close();
            else dialog.removeAttribute("open");
          })
          .catch((err) => {
            state.consentSubmitting = false;
            syncConsentConfirmBtn();
            if (els.consentErrorMsg) {
              els.consentErrorMsg.textContent = "保存确认状态失败（" + err.message + "），请重试。";
              els.consentErrorMsg.hidden = false;
            }
          });
      });
    }

    if (els.consentFooterBtn) {
      els.consentFooterBtn.addEventListener("click", () => openConsentModal(false));
    }
  }

  function loadConsentStatus() {
    return fetch("/api/consent", { cache: "no-store" })
      .then((r) => {
        if (!r.ok) throw new Error("HTTP " + r.status);
        return r.json();
      })
      .then((res) => {
        if (document.body.classList.contains("auth-locked") || document.body.classList.contains("auth-checking")) return;
        state.consentAccepted = Boolean(res && res.accepted);
        state.consentAcceptedAt = (res && res.accepted_at) || "";
        if (!state.consentAccepted) {
          openConsentModal(true);
        }
      })
      .catch(() => {});
  }

  // ---------- 赞赏弹窗 ----------

  function initDonate() {
    const dialog = els.donateModal;
    if (!dialog) return;

    const openDialog = () => {
      if (typeof dialog.showModal === "function") {
        if (!dialog.open) dialog.showModal();
      } else {
        dialog.setAttribute("open", "");
      }
    };

    if (els.donateFab) els.donateFab.addEventListener("click", openDialog);
    if (els.donateFooterBtn) els.donateFooterBtn.addEventListener("click", openDialog);

    if (!("closedBy" in HTMLDialogElement.prototype)) {
      const outside = (e) => {
        const r = dialog.getBoundingClientRect();
        return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
      };
      let downOut = false;
      dialog.addEventListener("pointerdown", (e) => { downOut = outside(e); });
      dialog.addEventListener("pointerup", (e) => {
        if (downOut && outside(e)) dialog.close();
        downOut = false;
      });
    }

    const donateTabs = Array.from(document.querySelectorAll("[data-donate-tab]"));
    const activateDonateTab = (tab) => {
      donateTabs.forEach((t) => {
        const active = t === tab;
        t.classList.toggle("active", active);
        t.setAttribute("aria-selected", String(active));
      });
      const panel = document.getElementById("donateQrPanel");
      if (panel && tab.id) panel.setAttribute("aria-labelledby", tab.id);
      const key = tab.getAttribute("data-donate-tab");
      const cfg = DONATE_IMG[key];
      if (els.donateQr && cfg) {
        els.donateQr.src = cfg.src;
        els.donateQr.alt = cfg.alt;
      }
    };
    donateTabs.forEach((tab, idx) => {
      tab.addEventListener("click", () => activateDonateTab(tab));
      tab.addEventListener("keydown", (e) => {
        if (e.key === "ArrowRight" || e.key === "ArrowLeft") {
          e.preventDefault();
          const next = donateTabs[(idx + (e.key === "ArrowRight" ? 1 : -1) + donateTabs.length) % donateTabs.length];
          if (next) {
            next.focus();
            activateDonateTab(next);
          }
        }
      });
    });
  }

  // ---------- 设备切换胶囊 ----------

  function isLifespanEstimateEnabled() {
    return Boolean(state.settings && state.settings.show_lifespan_estimate);
  }

  function isSmartSystemDevice(dev) {
    return Boolean(dev && dev.kind && dev.kind !== "emmc");
  }

  function isExt4EstDevice(dev) {
    return Boolean(dev && dev.health && dev.health.source === "ext4_lifetime");
  }

  function isExt4BreakerDevice(dev) {
    if (!isExt4EstDevice(dev)) return false;
    const lbl = String((dev && dev.health && dev.health.level_label) || "");
    const hl = String((dev && dev.health && dev.health.headline) || "");
    return lbl.includes("熔断") || hl.includes("熔断");
  }

  function validWorstLifeTime(a, b) {
    const va = Number(a);
    const vb = Number(b);
    let w = 0;
    if (va >= 1 && va <= 11 && va > w) w = va;
    if (vb >= 1 && vb <= 11 && vb > w) w = vb;
    return w;
  }

  function getActiveDevice() {
    if (!state.devices.length) return null;
    return state.devices.find((d) => d.name === state.currentDevice) || state.devices[0];
  }

  function renderDevicePills() {
    const devices = state.devices || [];
    const activeDev = getActiveDevice();
    const isNVMeBridge = activeDev && activeDev.kind === "emmc_nvme_bridge";
    const isSATABridge = activeDev && activeDev.kind === "emmc_sata_bridge";
    const isGenericSys = activeDev && (activeDev.kind === "nvme_sys" || activeDev.kind === "sata_sys");

    if (els.cockpitTitleText) {
      els.cockpitTitleText.textContent = isGenericSys
        ? "系统盘健康监测"
        : "eMMC 系统盘健康监测";
    }
    if (els.cockpitModeBadge) {
      if (isNVMeBridge) {
        els.cockpitModeBadge.textContent = "BayHub 桥接";
        els.cockpitModeBadge.hidden = false;
      } else if (isExt4EstDevice(activeDev)) {
        els.cockpitModeBadge.textContent = isLifespanEstimateEnabled() ? "ext4 估算" : "ext4 实测";
        els.cockpitModeBadge.hidden = false;
      } else if (isSATABridge) {
        els.cockpitModeBadge.textContent = "SATA 桥接";
        els.cockpitModeBadge.hidden = false;
      } else if (isGenericSys) {
        els.cockpitModeBadge.textContent = activeDev.kind === "nvme_sys" ? "NVMe" : "SATA";
        els.cockpitModeBadge.hidden = false;
      } else {
        els.cockpitModeBadge.hidden = true;
      }
    }

    const showEst = isLifespanEstimateEnabled();
    const effectiveDevLevel = (d) => {
      if (isExt4EstDevice(d) && d.size_bytes > 0 && d.ext4_total_written_bytes > 0) {
        if (isExt4BreakerDevice(d)) return "warn";
        if (!showEst) return "ok";
        const usedP = Math.min(100, Math.round((Number(d.ext4_total_written_bytes) / (Number(d.size_bytes) * state.enduranceFactor)) * 100));
        return usedP >= 80 ? "warn" : "ok";
      }
      return safeLevel(d.health && d.health.level);
    };

    if (els.fleetSummaryPill) {
      const counts = { ok: 0, warn: 0, crit: 0 };
      devices.forEach((d) => {
        const lvl = effectiveDevLevel(d);
        if (counts[lvl] != null) counts[lvl]++;
      });
      if (!devices.length) {
        els.fleetSummaryPill.textContent = "未检测到系统盘";
      } else {
        els.fleetSummaryPill.textContent = "共 " + devices.length + " 块 · 正常 " + counts.ok + " · 关注 " + counts.warn + " · 高危 " + counts.crit;
      }
    }

    if (!els.devicePills) return;
    if (!devices.length) {
      els.devicePills.innerHTML = "";
      return;
    }

    const focusedPill = captureFocusKey(els.devicePills, "data-pick-dev");
    els.devicePills.innerHTML = devices.map((d) => {
      const active = d.name === state.currentDevice;
      const lvl = effectiveDevLevel(d);
      const isSmart = isSmartSystemDevice(d);
      const isExt4 = isExt4EstDevice(d);
      const isExt4Breaker = isExt4BreakerDevice(d);
      const worstTyp = isSmart ? -1 : validWorstLifeTime(d.life_time_typ_a, d.life_time_typ_b);
      let tagText = "";
      if (!isSmart && worstTyp === 11) {
        tagText = d.pre_eol_info === 3
          ? "高危 · EOL紧急"
          : (d.pre_eol_info === 2 ? "超标称 · EOL预警" : (d.pre_eol_info === 1 ? "超标称 · EOL正常" : "超标称"));
      } else if (isExt4 && d.size_bytes > 0 && d.ext4_total_written_bytes > 0) {
        if (!showEst) {
          tagText = isExt4Breaker ? ("探测已熔断 · 已写 " + fmtBytesTotal(d.ext4_total_written_bytes)) : ("ext4 · 已写 " + fmtBytesTotal(d.ext4_total_written_bytes));
        } else {
          const usedP = Math.min(100, Math.round((Number(d.ext4_total_written_bytes) / (Number(d.size_bytes) * state.enduranceFactor)) * 100));
          tagText = isExt4Breaker && usedP < 80
            ? ("探测已熔断 · 估算余" + Math.max(0, 100 - usedP) + "%")
            : (usedP >= 100 ? "超标称(" + state.enduranceFactor + "×)" : "估算 · 余" + Math.max(0, 100 - usedP) + "%");
        }
      } else {
        const remain = d.health && d.health.used_percent >= 0 ? Math.max(0, 100 - d.health.used_percent) + "%" : "—";
        tagText = EOL_SHORT[lvl] + " · 余" + remain;
      }
      const rolePrefix = d.role && devices.length > 1 && d.role !== "主系统盘" ? d.role + " · " : "";
      return (
        '<button class="dev-pill" type="button" data-pick-dev="' + escapeHtml(d.name) + '" aria-pressed="' + active + '">' +
          '<span class="dev-pill-dot ' + lvl + '" aria-hidden="true"></span>' +
          "<span>" + escapeHtml(d.name) + "</span>" +
          '<span class="mini muted">' + escapeHtml(rolePrefix + tagText) + "</span>" +
        "</button>"
      );
    }).join("");

    els.devicePills.querySelectorAll("[data-pick-dev]").forEach((btn) => {
      btn.addEventListener("click", () => {
        const name = btn.getAttribute("data-pick-dev");
        if (name && name !== state.currentDevice) {
          const prevDev = state.currentDevice;
          state.currentDevice = name;
          if (!state.dailyIoDevice || state.dailyIoDevice === prevDev) {
            state.dailyIoDevice = name;
          }
          state.isolatedSeries.bps = null;
          state.isolatedSeries.iops = null;
          state.isolatedSeries.wear = null;
          clearActiveChartHover();
          renderAllDeviceViews();
          loadDeviceHistoryAndStats();
          if (state.eventScope === "current") loadEvents();
        }
      });
    });
    restoreFocusKey(els.devicePills, focusedPill);
  }

  // ---------- Row 1: 4 大 Stat 面板 ----------

  function miniAreaSparkSvg(vals, color) {
    if (!vals || vals.length < 2) return "";
    const w = 260;
    const h = 30;
    const max = Math.max(1, ...vals);
    const stepX = w / (vals.length - 1);
    const coords = vals.map((v, i) => [i * stepX, h - 3 - (Math.max(0, v) / max) * (h - 7)]);
    const linePath = coords.map((c, i) => (i === 0 ? "M" : "L") + c[0].toFixed(1) + " " + c[1].toFixed(1)).join(" ");
    const areaPath = linePath + " L " + w + " " + h + " L 0 " + h + " Z";
    return (
      '<svg viewBox="0 0 ' + w + " " + h + '" preserveAspectRatio="none" aria-hidden="true">' +
        '<defs><linearGradient id="writeSparkGrad" x1="0" y1="0" x2="0" y2="1">' +
          '<stop offset="0%" stop-color="' + color + '" stop-opacity="0.20"></stop>' +
          '<stop offset="100%" stop-color="' + color + '" stop-opacity="0.01"></stop>' +
        "</linearGradient></defs>" +
        '<path d="' + areaPath + '" fill="url(#writeSparkGrad)"></path>' +
        '<path d="' + linePath + '" fill="none" stroke="' + color + '" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"></path>' +
      "</svg>"
    );
  }

  function fmtBytesTotal(bytes) {
    if (bytes == null || Number.isNaN(bytes) || bytes < 0) return "—";
    if (bytes === 0) return "0 B";
    if (bytes >= 1e12) return (bytes / 1e12).toFixed(1) + " TB";
    if (bytes >= 1e9) return (bytes / 1e9).toFixed(1) + " GB";
    if (bytes >= 1e6) return (bytes / 1e6).toFixed(bytes >= 10e6 ? 0 : 1) + " MB";
    if (bytes >= 1e3) return (bytes / 1e3).toFixed(1) + " KB";
    return Math.round(bytes) + " B";
  }

  function fmtBytesPerDay(bytesPerDay) {
    if (bytesPerDay == null || Number.isNaN(bytesPerDay) || bytesPerDay <= 0) return "0 B/天";
    if (bytesPerDay >= 1e12) return (bytesPerDay / 1e12).toFixed(2) + " TB/天";
    if (bytesPerDay >= 1e9) return (bytesPerDay / 1e9).toFixed(2) + " GB/天";
    if (bytesPerDay >= 1e6) return (bytesPerDay / 1e6).toFixed(1) + " MB/天";
    if (bytesPerDay >= 1e3) return (bytesPerDay / 1e3).toFixed(1) + " KB/天";
    return Math.round(bytesPerDay) + " B/天";
  }

  function fmtRemainDays(days) {
    if (days == null || Number.isNaN(days)) return "—";
    if (days <= 0) return "0 天";
    if (days < 1) return "约 " + Math.max(1, Math.round(days * 24)) + " 小时";
    if (days < 45) return "约 " + days.toFixed(1).replace(/\.0$/, "") + " 天";
    if (days < 365) return "约 " + (days / 30.4375).toFixed(1) + " 个月";
    if (days <= 36500) return "约 " + (days / 365.25).toFixed(1) + " 年";
    return "> 100 年";
  }

  // v0.3.3：支持原生 eMMC（长期日均 + 档位校准 + 冷静分级）、BayHub 桥接 NVMe（SMART 实测 TBW 校准）与 Z425 桥接（ext4 超级块跨重启累计估算）
  function calcRemainingLifespan(dev, disk, enduranceFactor) {
    const isSmart = isSmartSystemDevice(dev);
    const isExt4Est = isExt4EstDevice(dev);
    const worstTyp = isSmart ? -1 : validWorstLifeTime(dev.life_time_typ_a, dev.life_time_typ_b);
    const sizeBytes = Number(dev.size_bytes) || 0;
    const ext4Written = Number(dev.ext4_total_written_bytes) || 0;
    const ext4AgeDays = Number(dev.ext4_age_days) || 0;
    const ext4Daily = Number(dev.ext4_daily_avg_bytes) || 0;

    let usedPct = dev.health && dev.health.used_percent >= 0 ? dev.health.used_percent : null;
    if (isExt4Est && sizeBytes > 0 && ext4Written > 0) {
      usedPct = Math.min(100, Math.round((ext4Written / (sizeBytes * enduranceFactor)) * 100));
    }
    const remainPct = !isSmart && worstTyp === 11 ? 0 : (usedPct != null ? Math.max(0, 100 - usedPct) : null);
    const remainFrac = remainPct != null ? remainPct / 100 : (!isSmart && dev.pre_eol_info === 1 ? 0.5 : null);

    const calibratedTierBytes = !isSmart ? (Number(disk && disk.calibrated_tier_bytes) || 0) : 0;
    const totalWrittenBytes = Number(dev.total_written_bytes) || 0;
    const powerOnHours = Number(dev.power_on_hours) || 0;

    let smartCalibrated = false;
    let tierCalibrated = false;
    let totalRatedBytes = sizeBytes > 0 ? sizeBytes * enduranceFactor : 0;
    let remainBytes = (totalRatedBytes > 0 && remainFrac != null) ? totalRatedBytes * remainFrac : null;

    if (isSmart && !isExt4Est && dev.smart_available && usedPct != null && usedPct >= 2 && totalWrittenBytes > 0) {
      totalRatedBytes = totalWrittenBytes / (usedPct / 100);
      remainBytes = Math.max(0, totalRatedBytes - totalWrittenBytes);
      smartCalibrated = true;
    } else if (isExt4Est && totalRatedBytes > 0 && ext4Written > 0) {
      remainBytes = Math.max(0, totalRatedBytes - ext4Written);
    } else if (!isSmart && calibratedTierBytes > 0 && worstTyp >= 1 && worstTyp <= 10) {
      // JEDEC 第 n 档代表已用 (n-1)*10% ~ n*10%，与 remainPct = 100 - (n-1)*10% 严格闭环：剩余 11-n 档（上限）
      totalRatedBytes = calibratedTierBytes * 10;
      remainBytes = calibratedTierBytes * Math.max(0, 11 - worstTyp);
      tierCalibrated = true;
    }

    const sampleWinSec = Math.max(0, Number(disk && disk.sample_window_seconds) || 0);
    const write24hBytes = disk ? Math.max(0, Number(disk.write_mib_24h) || 0) * 1024 * 1024 : 0;
    const instantBps = disk ? Math.max(0, Number(disk.write_bytes_per_sec) || 0) : 0;
    const dailyFrom24h = disk && sampleWinSec >= 60 ? write24hBytes * (86400 / Math.min(86400, sampleWinSec)) : 0;
    const dailyFromInstant = instantBps * 86400;
    const histDailyFromSmart = (isSmart && !isExt4Est && powerOnHours >= 24 && totalWrittenBytes > 0)
      ? (totalWrittenBytes / (powerOnHours / 24))
      : 0;

    const conf = (disk && disk.confidence) || "low";
    const trackedDays = Math.max(0, Number(disk && disk.tracked_days) || 0);
    const spikeDays = Math.max(0, Number(disk && disk.spike_filtered_days) || 0);
    let stableDaily = disk && Number(disk.stable_daily_bytes) > 0 ? Number(disk.stable_daily_bytes) : dailyFrom24h;
    let usedHistDailyFallback = false;
    let usedExt4Daily = false;
    let blendedWithExt4 = false;
    if (isExt4Est && ext4Daily >= 512) {
      stableDaily = ext4Daily;
      usedExt4Daily = true;
    } else if (!isSmart && ext4AgeDays >= 14 && ext4Daily >= 512 && (conf === "low" || trackedDays < 1)) {
      // 刚部署不足 1 个完整自然日时，优先采用 ext4 超级块跨重启历史真实日均，避免瞬时或单日更新尖峰放大误判
      stableDaily = ext4Daily;
      usedExt4Daily = true;
    } else if (!isSmart && ext4AgeDays >= 14 && ext4Daily >= 512 && trackedDays >= 1 && trackedDays < 14 && stableDaily >= 512) {
      // 部署后第 1~13 天平滑融合本地日均与长期 ext4 基线（并限制短期窗口尖峰不超基线 2.5× / +15GB），避免第 2 天系统 OTA 更新导致寿命断崖下跌
      const localCap = Math.max(ext4Daily * 2.5, ext4Daily + 15 * 1024 * 1024 * 1024);
      const dampedLocal = Math.min(stableDaily, localCap);
      const wLocal = Math.max(0.05, Math.min(1, trackedDays / 14));
      stableDaily = dampedLocal * wLocal + ext4Daily * (1 - wLocal);
      blendedWithExt4 = true;
    } else if (!isSmart && conf === "low" && ext4AgeDays >= 7 && ext4Daily >= 512) {
      stableDaily = ext4Daily;
      usedExt4Daily = true;
    } else if (stableDaily < 512 && histDailyFromSmart >= 512) {
      stableDaily = histDailyFromSmart;
      usedHistDailyFallback = true;
    } else if (stableDaily < 512 && !isSmart && ext4AgeDays >= 7 && ext4Daily >= 512) {
      stableDaily = ext4Daily;
      usedExt4Daily = true;
    }
    const hasTodayMetric = Boolean(disk && (disk.today_written_bytes != null || Number(disk.tracked_seconds) > 0 || Number(disk.tracked_days) > 0));
    const todayWritten = hasTodayMetric ? Math.max(0, Number(disk.today_written_bytes) || 0) : write24hBytes;
    const confLabel = (disk && disk.calibrated_note) || (disk && disk.confidence_label) || "样本积累中（可信度低）";
    let basisLabel = usedExt4Daily && !isExt4Est
      ? "基于 ext4 建盘 " + Math.round(ext4AgeDays) + " 天折算日均（本地基线建立中）"
      : blendedWithExt4
        ? "结合近 " + trackedDays + " 天与 ext4 建盘 " + Math.round(ext4AgeDays) + " 天历史日均平滑推算"
        : ((disk && disk.basis_label) || "基于累计日均写入量保守预估");

    const baseLvl = safeLevel(dev.health && dev.health.level);
    let timeText = "暂无数据";
    let level = baseLvl;
    let adjText = usedExt4Daily && !isExt4Est
      ? "ext4 实测 " + Math.round(ext4AgeDays) + " 天累计 " + fmtBytesTotal(ext4Written) + " · 本地日均基线建立中"
      : blendedWithExt4
        ? "已与 ext4 " + Math.round(ext4AgeDays) + " 天基线平滑融合（防单日更新尖峰误判）"
        : confLabel;
    let adjLevel = usedExt4Daily && !isExt4Est
      ? (ext4AgeDays >= 30 ? "ok" : "warn")
      : blendedWithExt4
        ? (ext4AgeDays >= 30 ? "ok" : "warn")
        : (conf === "high" ? "ok" : conf === "medium" ? "warn" : "unknown");
    const budgetBelowExt4 = Boolean(!isSmart && !tierCalibrated && totalRatedBytes > 0 && ext4Written > totalRatedBytes && usedPct != null && usedPct >= 20);
    let instantHint = "瞬时负荷参考：等待实时采样";
    const isOverNominal = Boolean(
      (!isSmart && worstTyp === 11) ||
      (isExt4Est && usedPct != null && usedPct >= 100) ||
      (!isExt4Est && remainFrac === 0)
    );
    const isThermalCrit = Boolean(
      isSmart && !isExt4Est && baseLvl === "crit" &&
      !(dev.critical_warning > 0) && !(dev.media_errors > 0) &&
      (dev.available_spare == null || Number(dev.available_spare) > 10) &&
      (String((dev.health && dev.health.level_label) || "").includes("过热") ||
       String((dev.health && dev.health.headline) || "").includes("温度过高"))
    );
    const isTrueCrit = Boolean(
      (!isSmart && dev.pre_eol_info === 3) ||
      (isSmart && !isExt4Est && (
        dev.critical_warning > 0 ||
        (dev.available_spare != null && dev.available_spare <= 10) ||
        baseLvl === "crit"
      ))
    );
    const trackedSecs = Number(disk && disk.tracked_seconds) || 0;
    const hasMeasuredWindow = Boolean(
      usedExt4Daily ||
      usedHistDailyFallback ||
      (conf && conf !== "low") ||
      sampleWinSec >= 60 ||
      trackedSecs >= 60
    );
    let isWarmup = false;

    if (isThermalCrit) {
      basisLabel = "硬盘温度传感器高危告警";
      timeText = "严重过热";
      level = "crit";
      adjText = "硬盘温度已超安全阈值 · 请尽快检查机箱散热风道与风扇转速";
      adjLevel = "crit";
      instantHint = "提示：你的照片与文件保存在独立硬盘存储池中；高温可能触发降速或掉盘保护，建议优先排查散热";
    } else if (isTrueCrit) {
      basisLabel = "官方固件高危告警（以硬件状态为准）";
      timeText = "临近失效";
      level = "crit";
      adjText = "官方固件已触发高危告警 · 建议立即备份系统配置与重要数据";
      adjLevel = "crit";
      instantHint = "提示：你的照片与文件保存在独立硬盘存储池中，不会随系统盘直接丢失";
    } else if (isOverNominal) {
      basisLabel = isExt4Est
        ? "基于 ext4 累计写入与 " + enduranceFactor + "× 保守基准"
        : (isSmart ? "基于 SMART 已用寿命百分比" : "基于 JEDEC life_time 磨损档位");
      timeText = "超出标称";
      level = "warn";
      if (isExt4Est) {
        adjText = "ext4 累计已写 " + fmtBytesTotal(ext4Written) + " · 超出 " + enduranceFactor + "× 保守基准，可切换更高工艺基准参考";
      } else if (isSmart) {
        adjText = "SMART 已达标称耐写上限 · 建议结合备用块状态与写入趋势加强备份";
      } else if (dev.pre_eol_info === 2) {
        adjText = "已超标称寿命 (0x0B) · 备用块进入预警 (EOL 0x02)，建议加强配置备份";
      } else if (dev.pre_eol_info === 1) {
        adjText = "已超标称寿命 (0x0B) · 官方备用块仍正常，并非立刻损坏";
      } else {
        adjText = "已超标称寿命 (0x0B) · 固件未上报备用块预警，建议留意写入趋势";
      }
      adjLevel = "warn";
      instantHint = "提示：照片与文件保存在独立存储池中，并非立刻损坏；可结合下方「历史累计」排查高写入来源";
    } else if (isExt4Est) {
      const isExt4Breaker = isExt4BreakerDevice(dev);
      basisLabel = ext4AgeDays >= 1
        ? "基于 ext4 超级块 " + Math.round(ext4AgeDays) + " 天累计写入保守估算"
        : "基于 ext4 超级块累计写入保守估算";
      if (!sizeBytes || remainBytes == null) {
        timeText = "等待容量采样";
        level = isExt4Breaker ? "warn" : "unknown";
        adjText = "ext4 实测累计已写 " + fmtBytesTotal(ext4Written) + " · 未读取到设备容量";
        adjLevel = isExt4Breaker ? "warn" : "unknown";
      } else if (ext4AgeDays < 1 && trackedDays < 1 && trackedSecs < 86400) {
        isWarmup = true;
        const measuredTxt = trackedSecs >= 3600
          ? (trackedSecs / 3600).toFixed(1) + " 小时"
          : (Math.max(1, Math.round(Math.max(trackedSecs, sampleWinSec) / 60)) + " 分钟");
        basisLabel = "本地基线积累中（满 24 小时解锁年限估算）";
        level = (isExt4Breaker || (usedPct != null && usedPct >= 80)) ? "warn" : "ok";
        timeText = "监测满 24h 解锁";
        adjText = "ext4 实测已写 " + fmtBytesTotal(ext4Written) + " · 已连续监测 " + measuredTxt + " / 24 小时";
        adjLevel = isExt4Breaker ? "warn" : "unknown";
      } else if (stableDaily >= 512) {
        const days = remainBytes / stableDaily;
        level = (isExt4Breaker || (usedPct != null && usedPct >= 80)) ? "warn" : "ok";
        timeText = fmtRemainDays(days);
        if (days < 180) level = "warn";
        adjText = "ext4 实测累计已写 " + fmtBytesTotal(ext4Written) + " · 按 " + enduranceFactor + "× 保守基准估算";
        adjLevel = (!isExt4Breaker && (ext4AgeDays >= 30 || conf === "high")) ? "ok" : "warn";
      } else if (hasMeasuredWindow) {
        level = (isExt4Breaker || (usedPct != null && usedPct >= 80)) ? "warn" : "ok";
        timeText = "> 100 年";
        adjText = "ext4 实测累计已写 " + fmtBytesTotal(ext4Written) + " · 当前写入极低，余量充沛";
        adjLevel = isExt4Breaker ? "warn" : "ok";
      } else {
        isWarmup = true;
        level = (isExt4Breaker || (usedPct != null && usedPct >= 80)) ? "warn" : "ok";
        timeText = "基线建立中";
        adjText = "ext4 实测已写 " + fmtBytesTotal(ext4Written) + " · 刚启动采样，满 1 分钟后开始推算";
        adjLevel = isExt4Breaker ? "warn" : "unknown";
      }
      instantHint = disk
        ? ("当前实时写入 " + fmtBytesPerSec(instantBps) + " · 可在上方按场景切换主机等效耐写基准")
        : "可在上方按场景切换主机等效耐写基准（500× / 1000× / 1500× / 3000×）";
    } else if (isSmart && !dev.smart_available) {
      timeText = (dev.health && dev.health.level_label) || "待 SMART 授权";
      level = baseLvl || "unknown";
      adjText = (dev.health && dev.health.headline) || "开启 privileged: true 可读取寿命百分比与累计写入";
      adjLevel = baseLvl || "unknown";
      instantHint = disk ? ("当前实时写入 " + fmtBytesPerSec(instantBps) + "，日写入趋势不受影响") : "等待 /proc/diskstats 采样";
    } else if (isSmart && smartCalibrated) {
      const estFromHistory = powerOnHours >= 24 ? (powerOnHours / 24) * (remainPct / usedPct) : 0;
      const trackedDays = Number(disk && disk.tracked_days) || 0;
      const diskStable = disk ? Number(disk.stable_daily_bytes) || 0 : 0;
      const estFromDaily = (conf !== "low" && trackedDays >= 3 && diskStable > 1024 && remainBytes > 0) ? (remainBytes / diskStable) : 0;
      let days = 0;
      if (estFromDaily > 0 && estFromHistory > 0) {
        days = estFromDaily * 0.6 + estFromHistory * 0.4;
        basisLabel = "结合近 " + trackedDays + " 天日均与 SMART 历史损耗率";
      } else if (estFromHistory > 0) {
        days = estFromHistory;
        basisLabel = "基于 SMART 累计通电与已用损耗率推算";
      } else if (estFromDaily > 0) {
        days = estFromDaily;
        basisLabel = "基于近期日均写入与 SMART 推算 TBW";
      } else if (dev.est_remain_days != null && dev.est_remain_days > 0) {
        days = Number(dev.est_remain_days);
        basisLabel = "基于 SMART 实测损耗推算剩余服役时长";
      } else if (remainBytes > 0 && stableDaily >= 512 && (trackedDays >= 1 || trackedSecs >= 86400 || powerOnHours >= 24)) {
        days = remainBytes / stableDaily;
        basisLabel = "基于实测写入速率与 SMART 推算 TBW";
      }
      const tbwStr = (totalRatedBytes / 1e12).toFixed(1) + " TBW";
      if (days > 0) {
        timeText = fmtRemainDays(days);
        if (days < 180 && level === "ok") level = "warn";
        adjText = "SMART 实测校准 · 累计已写 " + fmtBytesTotal(totalWrittenBytes) + "（推算 ~" + tbwStr + "）";
        adjLevel = usedPct >= 5 || trackedDays >= 7 ? "ok" : "warn";
      } else if (powerOnHours < 24 && trackedDays < 1 && trackedSecs < 86400) {
        isWarmup = true;
        const measuredTxt = trackedSecs >= 3600
          ? (trackedSecs / 3600).toFixed(1) + " 小时"
          : (Math.max(1, Math.round(Math.max(trackedSecs, sampleWinSec) / 60)) + " 分钟");
        basisLabel = "本地基线积累中（满 24 小时解锁年限估算）";
        timeText = "监测满 24h 解锁";
        adjText = "SMART 推算 ~" + tbwStr + " · 已连续监测 " + measuredTxt + " / 24 小时";
        adjLevel = "unknown";
      } else {
        timeText = "> 100 年";
        adjText = "SMART 实测校准 · 推算总耐写 ~" + tbwStr;
        adjLevel = "ok";
      }
      if (dailyFromInstant >= 512 && remainBytes > 0) {
        const instDays = remainBytes / dailyFromInstant;
        if (stableDaily >= 512 && dailyFromInstant > stableDaily * 2.5) {
          instantHint = "瞬时负荷参考：当前写入偏高（" + fmtBytesPerSec(instantBps) + "），若持续按此刻速率折合 " + fmtRemainDays(instDays);
        } else if (stableDaily >= 512 && dailyFromInstant < stableDaily * 0.6) {
          instantHint = "瞬时负荷参考：此刻处于低写空闲期（" + fmtBytesPerSec(instantBps) + "），主预估保持长期平稳";
        } else {
          instantHint = "瞬时负荷参考：当前写入速率 " + fmtBytesPerSec(instantBps) + "（此刻折合 " + fmtRemainDays(instDays) + "）";
        }
      } else {
        instantHint = dev.role === "双系统备盘"
          ? "双系统冗余备盘当前处于静默待命状态"
          : "瞬时负荷参考：当前几乎无写入，主预估基于 SMART 实测损耗保持稳定";
      }
    } else if (isSmart && dev.smart_available && dev.est_remain_days != null && dev.est_remain_days > 0) {
      const days = Number(dev.est_remain_days);
      basisLabel = "基于 SMART 累计通电与已用损耗率推算";
      timeText = fmtRemainDays(days);
      if (days < 180 && level === "ok") level = "warn";
      adjText = "SMART 损耗率估算 · 已用 " + (usedPct != null ? usedPct + "%" : "—");
      adjLevel = powerOnHours >= 720 ? "ok" : "warn";
      instantHint = disk
        ? ("瞬时负荷参考：当前实时写入 " + fmtBytesPerSec(instantBps) + "，主预估基于 SMART 历史损耗率保持稳定")
        : "主预估基于 SMART 历史通电时长与磨损百分比推算";
    } else if (remainFrac == null) {
      timeText = "寄存器未上报寿命";
      level = "unknown";
      adjText = "当前设备未暴露 life_time 或可用寿命百分比";
      adjLevel = "unknown";
      instantHint = disk ? ("当前实时写入 " + fmtBytesPerSec(instantBps) + "，可关注右侧写入量与下方分区热点") : "等待 /proc/diskstats 采样";
    } else if (!sizeBytes || (!disk && !usedExt4Daily && !usedHistDailyFallback)) {
      timeText = "等待容量/写入采样";
      level = "unknown";
      adjText = "需获取设备容量及 /proc 写入计数";
      adjLevel = "unknown";
      instantHint = "等待 /proc/diskstats 采样建立基线";
    } else if (!usedExt4Daily && !usedHistDailyFallback && trackedDays < 1 && trackedSecs < 86400) {
      isWarmup = true;
      const measuredTxt = trackedSecs >= 3600
        ? (trackedSecs / 3600).toFixed(1) + " 小时"
        : (Math.max(1, Math.round(Math.max(trackedSecs, sampleWinSec) / 60)) + " 分钟");
      basisLabel = "本地基线积累中（满 24 小时解锁年限估算）";
      timeText = "监测满 24h 解锁";
      level = baseLvl === "unknown" ? "ok" : baseLvl;
      adjText = "已连续监测 " + measuredTxt + " / 24 小时 · 满 1 天后自动解锁，防短期突发写入拉偏";
      adjLevel = "unknown";
      instantHint = "瞬时负荷参考：当前实时写入 " + fmtBytesPerSec(instantBps) + "（短于 24 小时样本易受装机/系统更新影响，暂不外推年限）";
    } else if (stableDaily < 512) {
      timeText = "> 100 年";
      level = baseLvl === "unknown" ? "ok" : baseLvl;
      adjText = isSmart && usedPct != null && usedPct < 2 ? "损耗极低（已用 " + usedPct + "%）· 寿命余量充沛" : confLabel;
      adjLevel = "ok";
      instantHint = "瞬时负荷参考：当前写入极低，寿命余量充沛";
    } else {
      const days = remainBytes / stableDaily;
      timeText = fmtRemainDays(days);
      if (days < 180 && level === "ok") level = "warn";

      if (dailyFromInstant >= 512) {
        const instDays = remainBytes / dailyFromInstant;
        if (dailyFromInstant > stableDaily * 2.5) {
          instantHint = "瞬时负荷参考：当前写入偏高（" + fmtBytesPerSec(instantBps) + "），若持续按此刻速率折合 " + fmtRemainDays(instDays);
        } else if (dailyFromInstant < stableDaily * 0.6) {
          instantHint = "瞬时负荷参考：此刻处于低写空闲期（" + fmtBytesPerSec(instantBps) + "），主预估保持长期平稳";
        } else {
          instantHint = "瞬时负荷参考：当前写入与日均基本持平（此刻折合 " + fmtRemainDays(instDays) + "）";
        }
      } else {
        instantHint = "瞬时负荷参考：当前几乎无写入，主预估基于长期日均保持稳定";
      }
    }

    if (spikeDays > 0 && !isThermalCrit && !isTrueCrit && !isOverNominal && !isWarmup && !String(adjText).includes("尖峰")) {
      adjText += " · 已平滑过滤 " + spikeDays + " 天高写尖峰";
    }

    return {
      isSmart,
      isExt4Est,
      isTrueCrit,
      isThermalCrit,
      isWarmup,
      smartCalibrated,
      tierCalibrated,
      usedHistDailyFallback,
      usedExt4Daily,
      blendedWithExt4,
      spikeFilteredDays: spikeDays,
      budgetBelowExt4,
      isOverNominal,
      usedPct,
      remainPct,
      remainBytes,
      totalRatedBytes,
      effectiveDailyBytes: stableDaily,
      todayWritten,
      dailyFrom24h,
      dailyFromInstant,
      instantBps,
      write24hBytes,
      basisLabel,
      timeText,
      level,
      adjText,
      adjLevel,
      instantHint,
      worstTyp,
    };
  }

  const lastHtmlMap = new WeakMap();
  function setHtmlIfChanged(el, html) {
    if (!el) return;
    if (lastHtmlMap.get(el) === html) return;
    lastHtmlMap.set(el, html);
    el.innerHTML = html;
  }

  function lifespanRingSvg(pct, lvl, isOverNominal, isNativeEmmc, opts) {
    const cx = 76;
    const cy = 76;
    const r = 56;
    const circ = 2 * Math.PI * r;
    const customCenter = opts && opts.centerMain != null;
    const validPct = opts && opts.forceArcPct != null
      ? Math.min(100, Math.max(0, Number(opts.forceArcPct) || 0))
      : (isOverNominal ? 100 : (pct != null ? Math.min(100, Math.max(0, pct)) : 0));
    const offset = circ * (1 - validPct / 100);
    const safeLvl = safeLevel(lvl);
    const gradMap = {
      ok: ["var(--ok-a)", "var(--ok-b)"],
      warn: ["var(--warn-a)", "var(--warn-b)"],
      crit: ["var(--crit-a)", "var(--crit-b)"],
      unknown: ["var(--off)", "var(--off)"],
    };
    const [cA, cB] = gradMap[safeLvl] || gradMap.unknown;
    let ticks = "";
    for (let i = 0; i < 48; i++) {
      const ang = (i * 7.5 - 90) * (Math.PI / 180);
      const major = i % 12 === 0;
      const mid = !major && i % 4 === 0;
      const r1 = major ? 66.5 : mid ? 68 : 69.5;
      const r2 = 72.5;
      const x1 = cx + r1 * Math.cos(ang);
      const y1 = cy + r1 * Math.sin(ang);
      const x2 = cx + r2 * Math.cos(ang);
      const y2 = cy + r2 * Math.sin(ang);
      ticks += '<line x1="' + x1.toFixed(1) + '" y1="' + y1.toFixed(1) + '" x2="' + x2.toFixed(1) + '" y2="' + y2.toFixed(1) + '" stroke="var(--line-strong)" stroke-width="' + (major ? "1.6" : "1") + '" opacity="' + (major ? "0.72" : mid ? "0.42" : "0.24") + '" stroke-linecap="round"></line>';
    }
    let dotHtml = "";
    if (!isOverNominal && !customCenter && validPct > 3 && validPct < 100) {
      const endAng = (-90 + (validPct / 100) * 360) * (Math.PI / 180);
      const dotX = cx + r * Math.cos(endAng);
      const dotY = cy + r * Math.sin(endAng);
      dotHtml = '<circle cx="' + dotX.toFixed(1) + '" cy="' + dotY.toFixed(1) + '" r="3.8" fill="var(--surface)" stroke="' + cB + '" stroke-width="2.2"></circle>';
    }
    const labelPct = customCenter ? String(opts.centerMain) : (isOverNominal ? "超标称" : (pct != null ? pct + "%" : "--"));
    const subText = opts && opts.centerSub != null ? String(opts.centerSub) : (isOverNominal ? (isNativeEmmc ? "0x0B 溢出" : "100%+ 标称") : "标称余量");
    const pctCls = (isOverNominal || customCenter) ? (" is-over " + safeLvl) : "";
    return (
      '<svg class="lifespan-ring-svg" viewBox="0 0 152 152" aria-hidden="true">' +
        '<defs><linearGradient id="lifespanDialGrad" x1="0%" y1="0%" x2="100%" y2="100%">' +
          '<stop offset="0%" stop-color="' + cA + '"></stop>' +
          '<stop offset="100%" stop-color="' + cB + '"></stop>' +
        "</linearGradient></defs>" +
        ticks +
        '<circle cx="' + cx + '" cy="' + cy + '" r="' + (r - 12) + '" fill="var(--recess)" opacity="0.55"></circle>' +
        '<circle class="lifespan-ring-bg" cx="' + cx + '" cy="' + cy + '" r="' + r + '"></circle>' +
        '<circle class="lifespan-ring-arc" cx="' + cx + '" cy="' + cy + '" r="' + r + '" stroke="url(#lifespanDialGrad)" stroke-dasharray="' + circ.toFixed(1) + '" stroke-dashoffset="' + offset.toFixed(1) + '" transform="rotate(-90 ' + cx + " " + cy + ')"></circle>' +
        dotHtml +
      "</svg>" +
      '<div class="lifespan-ring-center">' +
        '<strong class="lifespan-ring-pct' + pctCls + '">' + escapeHtml(labelPct) + "</strong>" +
        '<span class="lifespan-ring-sub">' + escapeHtml(subText) + "</span>" +
      "</div>"
    );
  }

  function lifeTierTone(v) {
    if (v == null || v <= 0 || v > 11) return "unknown";
    if (v >= 11) return "crit";
    if (v >= 9) return "warn";
    if (v >= 7) return "amber";
    return "ok";
  }

  function fmtHexByte(v) {
    if (v == null || v < 0) return "--";
    return "0x" + Number(v).toString(16).toUpperCase().padStart(2, "0");
  }

  function renderLifeMeterRow(label, regCode, val, areaTitle, areaBody) {
    const valid = val != null && val >= 1 && val <= 11;
    const tone = lifeTierTone(val);
    const clamped = valid ? Math.min(val, 10) : 0;
    const pct = clamped * 10;
    const hex = val != null && val >= 0 ? fmtHexByte(val) : "--";
    let rangeTxt = "暂无数据";
    let stepSub = "等待读数";
    if (val != null && val < 0) {
      rangeTxt = "不支持";
      stepSub = "固件未暴露";
    } else if (val === 11) {
      rangeTxt = "超出标称 >100%";
      stepSub = "第 11 档溢出";
    } else if (val > 11) {
      rangeTxt = "保留值 (" + hex + ")";
      stepSub = "非标区间";
    } else if (valid) {
      rangeTxt = (val - 1) * 10 + "~" + val * 10 + "%";
      stepSub = "第 " + val + " / 10 档";
    }

    let hitSpans = "";
    for (let i = 1; i <= 10; i++) {
      const stateStr = !valid ? "暂无有效读数" : (i < val ? "已消耗经过" : i === val ? "★ 当前所在档位" : "未消耗余量");
      const segTitle = label + " · 第 " + i + " 档 (" + fmtHexByte(i) + ")";
      const segBody = "标称磨损区间：" + (i - 1) * 10 + "% ~ " + i * 10 + "%\n当前状态：" + stateStr;
      hitSpans += '<span data-tip-title="' + escapeHtml(segTitle) + '" data-tip-body="' + escapeHtml(segBody) + '"></span>';
    }
    const ovTitle = label + " · 第 11 档溢出 (0x0B)";
    const ovBody = "表示已超出厂商保守标称 P/E 上限（>100%）。只要下方 pre_eol 备用块仍处于 0x01 正常区，颗粒通常仍可继续运行。";
    const knobHtml = valid && val <= 10 ? '<span class="meter-knob ' + tone + '" style="left:' + pct + '%"></span>' : "";

    return (
      '<div class="life-block">' +
        '<div class="life-header">' +
          '<span class="life-title-wrap" data-tip-title="' + escapeHtml(areaTitle) + '" data-tip-body="' + escapeHtml(areaBody) + '">' +
            '<span class="life-name">' + escapeHtml(label) + "</span>" +
            '<span class="reg-chip">' + escapeHtml(regCode + " · " + hex) + "</span>" +
          "</span>" +
          '<span class="life-readout">' +
            '<span class="life-pct ' + tone + '">' + escapeHtml(rangeTxt) + "</span>" +
            '<span class="life-step-sub">' + escapeHtml(stepSub) + "</span>" +
          "</span>" +
        "</div>" +
        '<div class="wafer-housing">' +
          '<div class="meter-track">' +
            '<div class="meter-fill ' + tone + '" style="width:' + pct + '%"></div>' +
            '<div class="meter-ticks" aria-hidden="true">' + "<span></span>".repeat(10) + "</div>" +
            knobHtml +
            '<div class="meter-hit-overlay">' + hitSpans + "</div>" +
          "</div>" +
          '<span class="wafer-cut" aria-hidden="true"></span>' +
          '<span class="overflow-pill' + (val === 11 ? " active" : "") + '" data-tip-title="' + escapeHtml(ovTitle) + '" data-tip-body="' + escapeHtml(ovBody) + '">0x0B+</span>' +
        "</div>" +
      "</div>"
    );
  }

  function renderSmartMeterRow(label, chip, pct, tone, valText, subText, tipTitle, tipBody) {
    const safePct = pct != null && Number.isFinite(pct) ? Math.min(100, Math.max(0, pct)) : 0;
    const knobHtml = pct != null && Number.isFinite(pct) && safePct > 0
      ? '<span class="meter-knob ' + tone + '" style="left:' + safePct.toFixed(1) + '%"></span>'
      : "";
    return (
      '<div class="life-block">' +
        '<div class="life-header">' +
          '<span class="life-title-wrap" data-tip-title="' + escapeHtml(tipTitle) + '" data-tip-body="' + escapeHtml(tipBody) + '">' +
            '<span class="life-name">' + escapeHtml(label) + "</span>" +
            (chip ? '<span class="reg-chip">' + escapeHtml(chip) + "</span>" : "") +
          "</span>" +
          '<span class="life-readout">' +
            '<span class="life-pct ' + tone + '">' + escapeHtml(valText) + "</span>" +
            (subText ? '<span class="life-step-sub">' + escapeHtml(subText) + "</span>" : "") +
          "</span>" +
        "</div>" +
        '<div class="wafer-housing no-overflow">' +
          '<div class="meter-track" data-tip-title="' + escapeHtml(tipTitle) + '" data-tip-body="' + escapeHtml(tipBody) + '">' +
            '<div class="meter-fill ' + tone + '" style="width:' + safePct.toFixed(1) + '%"></div>' +
            '<div class="meter-ticks" aria-hidden="true">' + "<span></span>".repeat(10) + "</div>" +
            knobHtml +
          "</div>" +
        "</div>" +
      "</div>"
    );
  }

  function renderPreEolTray(eolCode, rawHex, worstTyp) {
    const stages = [
      {
        code: 1,
        hex: "0x01",
        name: "备用块充足",
        sub: "已耗 < 80% · 正常",
        cls: "s-ok",
        tipTitle: "PRE_EOL_INFO = 0x01（Normal）",
        tipBody: "官方固件判定保留备用块消耗低于 80%，坏块替换与磨损均衡余量充裕。",
      },
      {
        code: 2,
        hex: "0x02",
        name: "备用块预警",
        sub: "已耗 80~90% · 留意",
        cls: "s-warn",
        tipTitle: "PRE_EOL_INFO = 0x02（Warning）",
        tipBody: "官方固件提示备用块消耗已达 80%~90%，建议排查高写进程并提前备份系统配置。",
      },
      {
        code: 3,
        hex: "0x03",
        name: "备用块告急",
        sub: "已耗 ≥ 90% · 只读风险",
        cls: "s-crit",
        tipTitle: "PRE_EOL_INFO = 0x03（Urgent）",
        tipBody: "官方固件发出高危告警：备用块消耗 ≥ 90%，随时可能触发只读保护，请立即备份。",
      },
    ];
    let summary = "寄存器未返回有效的 pre_eol_info 读数";
    if (eolCode === 1) {
      if (worstTyp === 11) {
        summary = "定心丸：虽然标称擦写已超保守上限 (0x0B)，但固件备用块仍充足 (0x01)，颗粒仍可继续运行";
      } else if (worstTyp >= 7) {
        summary = "官方固件判定备用块充足（已耗 < 80%），虽已进入磨损后半程，仍可稳定服役";
      } else {
        summary = "官方固件判定健康充裕（备用块已耗 < 80%），处于理想健康区间";
      }
    } else if (eolCode === 2) {
      summary = "官方固件预警：预留备用块已消耗 80%~90% (0x02)，建议加强配置备份并留意下方高写进程";
    } else if (eolCode === 3) {
      summary = "官方固件危急告警：预留备用块消耗 ≥ 90% (0x03)，存在进入只读保护风险，请优先导出系统配置";
    }
    const chipHex = rawHex || (eolCode >= 1 && eolCode <= 3 ? fmtHexByte(eolCode) : "--");
    return (
      '<div class="eol-head">' +
        '<span class="life-title-wrap">' +
          '<span class="life-name">官方备用块红线</span>' +
          '<span class="reg-chip">pre_eol_info · ' + escapeHtml(chipHex) + "</span>" +
        "</span>" +
        '<span class="eol-head-sub">JEDEC 三级固件判定</span>' +
      "</div>" +
      '<div class="eol-tray">' +
        stages.map((s) => (
          '<div class="eol-slot ' + s.cls + (eolCode === s.code ? " active" : "") + '" data-tip-title="' + escapeHtml(s.tipTitle) + '" data-tip-body="' + escapeHtml(s.tipBody) + '">' +
            '<div class="eol-slot-top">' +
              '<span class="eol-slot-name"><span class="eol-led" aria-hidden="true"></span>' + escapeHtml(s.name) + "</span>" +
              '<span class="eol-slot-hex">' + escapeHtml(s.hex) + "</span>" +
            "</div>" +
            '<span class="eol-slot-sub">' + escapeHtml(s.sub) + "</span>" +
          "</div>"
        )).join("") +
      "</div>" +
      '<p class="eol-summary">' + escapeHtml(summary) + "</p>"
    );
  }

  function fmtDwpdCompact(dwpd) {
    if (dwpd == null || !Number.isFinite(dwpd)) return "—";
    if (dwpd < 1) {
      const pct = dwpd * 100;
      return (pct > 0 && pct < 0.1 ? pct.toFixed(2) : pct.toFixed(1)) + "%";
    }
    return dwpd.toFixed(2) + "×";
  }

  function dwpdToneAndLabel(dwpd) {
    if (dwpd == null || !Number.isFinite(dwpd)) return { tone: "unknown", label: "待采样" };
    if (dwpd >= 1) return { tone: "crit", label: "超整盘容量" };
    if (dwpd >= 0.7) return { tone: "warn", label: "偏高负荷" };
    if (dwpd >= 0.3) return { tone: "amber", label: "中高负荷" };
    if (dwpd >= 0.1) return { tone: "ok", label: "温和负荷" };
    return { tone: "ok", label: "极轻负荷" };
  }

  function initCockpitTooltips() {
    const sec = document.getElementById("sec-cockpit");
    const tip = els.cockpitTip;
    if (!sec || !tip) return;
    let activeTarget = null;

    const place = (x, y) => {
      const pad = 12;
      const rect = tip.getBoundingClientRect();
      let left = x + 14;
      let top = y + 14;
      if (left + rect.width > window.innerWidth - pad) left = x - rect.width - 14;
      if (top + rect.height > window.innerHeight - pad) top = y - rect.height - 14;
      tip.style.left = Math.max(pad, left) + "px";
      tip.style.top = Math.max(pad, top) + "px";
    };

    const showFor = (el, clientX, clientY) => {
      const title = el.getAttribute("data-tip-title") || "";
      const body = el.getAttribute("data-tip-body") || "";
      if (!title && !body) return;
      tip.textContent = "";
      if (title) {
        const strong = document.createElement("strong");
        strong.textContent = title;
        tip.appendChild(strong);
      }
      if (body) {
        const lines = body.split("\n");
        lines.forEach((line, idx) => {
          if (title || idx > 0) tip.appendChild(document.createElement("br"));
          tip.appendChild(document.createTextNode(line));
        });
      }
      tip.hidden = false;
      place(clientX, clientY);
    };

    const hide = () => {
      activeTarget = null;
      tip.hidden = true;
    };

    sec.addEventListener("pointerover", (e) => {
      const hit = e.target && e.target.closest ? e.target.closest("[data-tip-title],[data-tip-body]") : null;
      if (!hit || !sec.contains(hit)) return;
      activeTarget = hit;
      showFor(hit, e.clientX, e.clientY);
    });
    sec.addEventListener("pointermove", (e) => {
      if (!activeTarget || tip.hidden) return;
      place(e.clientX, e.clientY);
    });
    sec.addEventListener("pointerout", (e) => {
      if (!activeTarget) return;
      const related = e.relatedTarget;
      if (related && activeTarget.contains(related)) return;
      const next = related && related.closest ? related.closest("[data-tip-title],[data-tip-body]") : null;
      if (next && sec.contains(next)) {
        activeTarget = next;
        showFor(next, e.clientX, e.clientY);
        return;
      }
      hide();
    });
    sec.addEventListener("pointerleave", hide);
    window.addEventListener("scroll", hide, { passive: true, capture: true });
    document.addEventListener("pointerdown", (e) => {
      if (tip.hidden) return;
      if (activeTarget && e.target && activeTarget.contains(e.target)) return;
      hide();
    });
    document.addEventListener("keydown", (e) => {
      if (e.key === "Escape" && !tip.hidden) hide();
    });
  }

  function renderTopStats() {
    const dev = getActiveDevice();
    const diskGroup = getActiveDiskGroup();
    const disk = diskGroup ? diskGroup.disk : null;

    if (dev) {
      const showEst = isLifespanEstimateEnabled();
      const isSmart = isSmartSystemDevice(dev);
      const isExt4Est = isExt4EstDevice(dev);
      const isExt4Breaker = isExt4BreakerDevice(dev);
      const lvl = safeLevel(dev.health && dev.health.level);
      const worstTyp = (isSmart || isExt4Est) ? -1 : validWorstLifeTime(dev.life_time_typ_a, dev.life_time_typ_b);
      const calc = calcRemainingLifespan(dev, disk, state.enduranceFactor);

      if (els.lifespanPanelTitle) {
        els.lifespanPanelTitle.textContent = showEst ? "健康余量与寿命预估" : "系统盘健康余量";
      }

      const isCalibrated = Boolean(calc.smartCalibrated || calc.tierCalibrated);
      if (els.enduranceWrap) els.enduranceWrap.hidden = !showEst || isCalibrated;
      if (els.smartCalibBadge) {
        els.smartCalibBadge.hidden = !showEst || !isCalibrated;
        els.smartCalibBadge.textContent = calc.smartCalibrated ? "SMART 实测校准" : "实测磨损校准";
      }

      if (els.lifespanDevTag) {
        const roleTag = dev.role ? " (" + dev.role + ")" : "";
        const devTagText = dev.name + roleTag + (dev.model ? " · " + dev.model : "");
        els.lifespanDevTag.textContent = devTagText;
        els.lifespanDevTag.title = devTagText;
      }

      // 客观硬件判定视图（默认关闭寿命年限估算时展示，零估算干扰、不因短期日均写入拉高焦虑）
      let objLevel = lvl;
      let objKicker = isSmart ? "SMART 官方固件健康判定" : "JEDEC 寄存器硬件判定";
      let objBigText = "等待读数";
      let objBadgeText = "等待硬件寄存器读数";
      let objBadgeLevel = "unknown";
      let objHintText = "当前实时写入 " + fmtBytesPerSec(calc.instantBps);
      const trackedDays = Number(disk && disk.tracked_days) || 0;

      if (!showEst) {
        if (calc.isThermalCrit) {
          objLevel = "crit";
          objKicker = "硬盘温度传感器高危告警";
          objBigText = "严重过热";
          objBadgeText = "硬盘温度已超安全阈值 · 请尽快检查机箱散热风道与风扇";
          objBadgeLevel = "crit";
          objHintText = "提示：你的照片与文件保存在独立硬盘存储池中；高温可能触发降速保护，建议优先排查散热";
        } else if (calc.isTrueCrit) {
          objLevel = "crit";
          objKicker = "官方固件高危告警（以硬件状态为准）";
          objBigText = "高危告警";
          objBadgeText = !isSmart && dev.pre_eol_info === 3
            ? "官方备用块严重不足 (EOL 0x03) · 建议立即备份系统配置"
            : "官方固件已触发高危告警 · 建议立即备份系统配置与重要数据";
          objBadgeLevel = "crit";
          objHintText = "提示：你的照片与文件保存在独立硬盘存储池中，不会随系统盘直接丢失";
        } else if (isExt4Est) {
          objLevel = isExt4Breaker ? "warn" : "ok";
          objKicker = isExt4Breaker ? "SMART 超时已自动熔断 · ext4 实测追踪" : "ext4 超级块实测写入追踪";
          objBigText = isExt4Breaker ? "探测已熔断" : "写入追踪中";
          objBadgeText = (isExt4Breaker ? "SMART 探测超时避让中" : "无 SMART 透传") + " · 建盘累计写入 " + fmtBytesTotal(dev.ext4_total_written_bytes) +
            (dev.ext4_age_days >= 1 ? "（建盘约 " + Math.round(dev.ext4_age_days) + " 天）" : "");
          objBadgeLevel = isExt4Breaker ? "warn" : "brand";
          objHintText = "当前实时写入 " + fmtBytesPerSec(calc.instantBps) +
            (dev.ext4_daily_avg_bytes > 0 ? " · 建盘折算日均 " + fmtBytesPerDay(dev.ext4_daily_avg_bytes) : "");
        } else if (isSmart && !dev.smart_available) {
          objLevel = lvl || "unknown";
          objBigText = (dev.health && dev.health.level_label) || "待 SMART 授权";
          objBadgeText = (dev.health && dev.health.headline) || "开启 privileged: true 可读取寿命百分比与累计写入";
          objBadgeLevel = lvl || "unknown";
          objHintText = disk ? ("当前实时写入 " + fmtBytesPerSec(calc.instantBps) + " · 写入趋势监控正常") : "等待 /proc/diskstats 采样";
        } else if (calc.isOverNominal) {
          objLevel = "warn";
          objBigText = "超出标称";
          objBadgeLevel = "warn";
          if (!isSmart) {
            objBadgeText = dev.pre_eol_info === 2
              ? "已超标称 (0x0B) · 官方备用块进入预警 (EOL 0x02)"
              : (dev.pre_eol_info === 1
                ? "已超标称 (0x0B) · 官方备用块仍正常 (EOL 0x01)，并非立刻损坏"
                : "已超标称 (0x0B) · 建议留意写入趋势与配置备份");
          } else {
            objBadgeText = "已达标称耐写上限 · 建议结合备用块余量留意备份";
          }
          objHintText = "提示：照片与文件保存在独立存储池中，并非立刻损坏；可结合下方排查高写入来源";
        } else if (!isSmart && dev.pre_eol_info === 2) {
          objLevel = "warn";
          objBigText = "备用块预警";
          objBadgeText = "官方备用块进入预警 (EOL 0x02) · 建议排查高写进程并备份配置";
          objBadgeLevel = "warn";
          objHintText = "当前实时写入 " + fmtBytesPerSec(calc.instantBps) + (trackedDays >= 1 ? " · 已连续监测 " + trackedDays + " 天" : "");
        } else if (lvl === "warn") {
          objLevel = "warn";
          objBigText = (dev.health && dev.health.level_label) || "磨损偏高";
          if (!isSmart) {
            const tierRange = worstTyp >= 1 && worstTyp <= 10 ? (" · 磨损第 " + worstTyp + " 档 (" + ((worstTyp - 1) * 10) + "%~" + (worstTyp * 10) + "%)") : "";
            objBadgeText = (dev.pre_eol_info === 1 ? "备用块正常 (EOL 0x01)" : "硬件状态关注") + tierRange;
          } else {
            objBadgeText = (dev.health && dev.health.headline) || "请结合下方硬件诊断持续留意";
          }
          objBadgeLevel = "warn";
          objHintText = "当前实时写入 " + fmtBytesPerSec(calc.instantBps) + (trackedDays >= 1 ? " · 已连续监测 " + trackedDays + " 天" : "");
        } else if (lvl === "ok") {
          objLevel = "ok";
          objBigText = "健康良好";
          objBadgeLevel = "ok";
          if (!isSmart) {
            const tierRange = worstTyp >= 1 && worstTyp <= 10 ? (" · 磨损第 " + worstTyp + " 档 (" + ((worstTyp - 1) * 10) + "%~" + (worstTyp * 10) + "%)") : "";
            objBadgeText = (dev.pre_eol_info === 1 ? "备用块正常 (EOL 0x01)" : "寄存器读数正常") + tierRange;
          } else {
            const spPart = dev.available_spare != null ? " · 备用块 " + dev.available_spare + "%" : "";
            const usedPart = calc.usedPct != null ? " · 已用寿命 " + calc.usedPct + "%" : "";
            objBadgeText = "SMART 状态正常" + spPart + usedPart;
          }
          objHintText = "当前实时写入 " + fmtBytesPerSec(calc.instantBps) +
            (trackedDays >= 1
              ? " · 本地已连续监测 " + trackedDays + " 天"
              : (dev.ext4_age_days >= 1 ? " · ext4 分区建盘约 " + Math.round(dev.ext4_age_days) + " 天" : " · 仅展示硬件客观读数"));
        } else {
          objLevel = "unknown";
          objBigText = "寄存器未上报";
          objBadgeText = "当前设备未暴露 life_time 或可用寿命百分比";
          objBadgeLevel = "unknown";
          objHintText = "当前实时写入 " + fmtBytesPerSec(calc.instantBps) + " · 写入趋势监控正常";
        }
      }

      const heroLevel = showEst ? calc.level : objLevel;

      if (els.lifespanRingHost) {
        if (!showEst && isExt4Est) {
          setHtmlIfChanged(els.lifespanRingHost, lifespanRingSvg(null, heroLevel, false, false, {
            centerMain: isExt4Breaker ? "熔断" : "ext4",
            centerSub: isExt4Breaker ? "SMART避让" : "实测追踪",
            forceArcPct: 100,
          }));
        } else {
          setHtmlIfChanged(els.lifespanRingHost, lifespanRingSvg(calc.remainPct, heroLevel, calc.isOverNominal, !isSmart && !isExt4Est));
        }
      }
      if (els.lifespanBasisKicker) {
        els.lifespanBasisKicker.textContent = showEst ? calc.basisLabel : objKicker;
      }
      if (els.lifespanRemainTime) {
        els.lifespanRemainTime.textContent = showEst ? calc.timeText : objBigText;
        els.lifespanRemainTime.className = "lifespan-big " + heroLevel;
      }
      if (els.lifespanAdjustBadge) {
        els.lifespanAdjustBadge.textContent = showEst ? calc.adjText : objBadgeText;
        const adjCls = showEst
          ? (calc.usedExt4Daily && calc.adjLevel === "ok" ? "brand" : calc.adjLevel)
          : objBadgeLevel;
        els.lifespanAdjustBadge.className = "lifespan-adj-badge " + adjCls;
      }
      if (els.lifespanInstantHint) {
        els.lifespanInstantHint.textContent = showEst ? calc.instantHint : objHintText;
      }

      // 中段槽位：开启估算时显示保守耐写额度进度条；默认关闭时改为客观实测写入摘要（不显示 1000× 猜测上限）
      const showBudgetBar = showEst && calc.totalRatedBytes > 0;
      if (els.lifespanBudgetBox) {
        if (!showEst) {
          els.lifespanBudgetBox.hidden = false;
          if (els.lifespanBudgetRail) els.lifespanBudgetRail.hidden = true;
          const topExtPart = (dev.ext4_partitions && dev.ext4_partitions.length) ? dev.ext4_partitions[0] : null;
          if (dev.ext4_total_written_bytes > 0) {
            if (els.lifespanBudgetTitle) els.lifespanBudgetTitle.textContent = "系统盘历史累计写入（ext4 实测）";
            if (els.lifespanBudgetTotal) {
              els.lifespanBudgetTotal.textContent = dev.ext4_age_days >= 1
                ? "分区建盘约 " + Math.round(dev.ext4_age_days) + " 天"
                : "跨重启累计";
              els.lifespanBudgetTotal.title = dev.ext4_age_days >= 1
                ? "取自主力 ext4 分区超级块 s_mkfs_time（分区格式化或出厂固件镜像制作时间，可能早于设备购买/激活日期）"
                : "";
            }
            if (els.lifespanBudgetUsed) {
              els.lifespanBudgetUsed.textContent = "建盘累计 " + fmtBytesTotal(dev.ext4_total_written_bytes);
            }
            if (els.lifespanBudgetRemain) {
              const hotMount = topExtPart ? (topExtPart.mount_point || topExtPart.device) : "";
              const hotTxt = hotMount
                ? "主力 " + hotMount + " (" + Number(topExtPart.share_percent || 0).toFixed(0) + "%)"
                : (dev.ext4_daily_avg_bytes > 0 ? "历史日均 " + fmtBytesPerDay(dev.ext4_daily_avg_bytes) : "客观实测计数");
              els.lifespanBudgetRemain.textContent = hotTxt;
              els.lifespanBudgetRemain.className = "budget-remain";
              els.lifespanBudgetRemain.title = "来自 Linux /sys/fs/ext4 跨重启累计写入计数，不含主观基准推算";
            }
          } else if (isSmart && dev.total_written_bytes > 0) {
            if (els.lifespanBudgetTitle) els.lifespanBudgetTitle.textContent = "SMART 累计写入与服役时长";
            if (els.lifespanBudgetTotal) {
              els.lifespanBudgetTotal.textContent = dev.power_on_hours > 0 ? "已通电 " + fmtHoursAsAge(dev.power_on_hours) : "SMART 实测";
              els.lifespanBudgetTotal.title = "";
            }
            if (els.lifespanBudgetUsed) {
              els.lifespanBudgetUsed.textContent = "累计写入 " + fmtBytesTotal(dev.total_written_bytes);
            }
            if (els.lifespanBudgetRemain) {
              els.lifespanBudgetRemain.textContent = dev.available_spare != null ? ("备用块余量 " + dev.available_spare + "%") : "客观固件读数";
              els.lifespanBudgetRemain.className = "budget-remain";
              els.lifespanBudgetRemain.title = "";
            }
          } else {
            if (els.lifespanBudgetTitle) els.lifespanBudgetTitle.textContent = "客观硬件监测模式";
            if (els.lifespanBudgetTotal) {
              els.lifespanBudgetTotal.textContent = "只读原始读数";
              els.lifespanBudgetTotal.title = "";
            }
            if (els.lifespanBudgetUsed) els.lifespanBudgetUsed.textContent = "当前仅展示硬件原始读数与真实写入量";
            if (els.lifespanBudgetRemain) {
              els.lifespanBudgetRemain.textContent = "理性参考";
              els.lifespanBudgetRemain.className = "budget-remain ok";
              els.lifespanBudgetRemain.title = "";
            }
          }
        } else {
          els.lifespanBudgetBox.hidden = !showBudgetBar;
          if (els.lifespanBudgetRail) els.lifespanBudgetRail.hidden = !showBudgetBar;
          if (showBudgetBar) {
            const totStr = fmtBytesTotal(calc.totalRatedBytes);
            const factorTag = calc.smartCalibrated ? "SMART" : (state.enduranceFactor + "×");
            if (els.lifespanBudgetTitle) {
              els.lifespanBudgetTitle.textContent = calc.smartCalibrated ? "推算耐写额度进度" : "保守耐写额度进度";
            }
            if (els.lifespanBudgetTotal) {
              els.lifespanBudgetTotal.textContent = "总额 " + totStr + " (" + factorTag + ")";
              els.lifespanBudgetTotal.title = "";
            }
            let barPct = 0;
            let usedText = "";
            if (dev.ext4_total_written_bytes > 0 && !calc.smartCalibrated) {
              const rawPct = (Number(dev.ext4_total_written_bytes) / calc.totalRatedBytes) * 100;
              barPct = Math.min(100, Math.max(0, rawPct));
              usedText = (isExt4Est ? "ext4 已写 " : "已写 ") + fmtBytesTotal(dev.ext4_total_written_bytes) + " (" + rawPct.toFixed(1) + "%)";
            } else if (isSmart && dev.total_written_bytes > 0) {
              const rawPct = calc.usedPct != null ? calc.usedPct : ((Number(dev.total_written_bytes) / calc.totalRatedBytes) * 100);
              barPct = Math.min(100, Math.max(0, rawPct));
              usedText = "累计写入 " + fmtBytesTotal(dev.total_written_bytes) + " (" + rawPct.toFixed(1) + "%)";
            } else if (calc.usedPct != null) {
              barPct = Math.min(100, Math.max(0, calc.usedPct));
              const estUsedBytes = calc.totalRatedBytes * (barPct / 100);
              usedText = "估算已耗 " + fmtBytesTotal(estUsedBytes) + " (" + barPct.toFixed(0) + "%)";
            } else {
              usedText = "等待累计写入数据";
            }

            let remainText = "—";
            if (calc.isOverNominal) {
              const overBytes = dev.ext4_total_written_bytes > calc.totalRatedBytes
                ? dev.ext4_total_written_bytes - calc.totalRatedBytes
                : 0;
              remainText = overBytes > 0 ? ("超出标称 +" + fmtBytesTotal(overBytes)) : "已超出标称上限";
            } else if (calc.budgetBelowExt4) {
              remainText = "当前基准偏保守";
            } else if (calc.remainBytes != null) {
              const hasDualBasis = !isExt4Est && !calc.smartCalibrated && dev.ext4_total_written_bytes > 0 && calc.remainPct != null;
              remainText = (isExt4Est ? "估算余 " : (hasDualBasis ? "按余量估余 " : "保守余 ")) + fmtBytesTotal(calc.remainBytes);
            }

            let barTone = "ok";
            if (calc.level === "crit" || (calc.isOverNominal && dev.pre_eol_info === 3)) barTone = "crit";
            else if (calc.isOverNominal || calc.budgetBelowExt4 || barPct >= 80) barTone = "warn";
            else if (barPct >= 60) barTone = "amber";

            if (els.lifespanBudgetFill) {
              els.lifespanBudgetFill.style.width = (calc.isOverNominal ? 100 : barPct).toFixed(1) + "%";
              els.lifespanBudgetFill.className = "budget-fill " + barTone;
            }
            if (els.lifespanBudgetUsed) els.lifespanBudgetUsed.textContent = usedText;
            if (els.lifespanBudgetRemain) {
              els.lifespanBudgetRemain.textContent = remainText;
              els.lifespanBudgetRemain.className = "budget-remain " + barTone;
              els.lifespanBudgetRemain.title = calc.budgetBelowExt4
                ? "当前所选 " + state.enduranceFactor + "× 基准总预算（" + totStr + "）已低于 ext4 实测建盘累计写入（" + fmtBytesTotal(dev.ext4_total_written_bytes) + "），建议调高耐写基准"
                : (!isExt4Est && !calc.smartCalibrated && dev.ext4_total_written_bytes > 0 && calc.remainPct != null
                  ? "按当前 JEDEC " + calc.remainPct + "% 标称余量 × " + totStr + " 保守推算；与 ext4 逻辑累计写入的差值反映写放大（WAF）与保留余量"
                  : "");
            }
          }
        }
      }

      // 底部 3 格核心指标（与中段槽位分工清晰、零重复）
      if (els.lifespanRateLabel) {
        els.lifespanRateLabel.textContent = calc.usedExt4Daily
          ? "建盘至今折算日均"
          : (calc.usedHistDailyFallback ? "历史折算日均写入" : "长期稳定日均写入");
      }
      if (els.lifespanRateVal) {
        els.lifespanRateVal.textContent = calc.isWarmup
          ? "采样中"
          : ((disk || calc.usedHistDailyFallback || calc.usedExt4Daily) ? fmtBytesPerDay(calc.effectiveDailyBytes) : "—");
        if (calc.usedExt4Daily) {
          els.lifespanRateVal.title = "基于 ext4 超级块建盘累计写入 " + fmtBytesTotal(dev.ext4_total_written_bytes) + " ÷ 建盘约 " + Math.round(dev.ext4_age_days || 0) + " 天";
        } else if (calc.usedHistDailyFallback) {
          els.lifespanRateVal.title = "基于 SMART 累计写入 " + fmtBytesTotal(dev.total_written_bytes) + " ÷ 已通电 " + fmtHoursAsAge(dev.power_on_hours);
        } else if (disk && (disk.avg_daily_bytes_7d > 0 || disk.avg_daily_bytes_30d > 0)) {
          els.lifespanRateVal.title = "近 7 天日均 " + fmtBytesPerDay(disk.avg_daily_bytes_7d) + " · 近 30 天日均 " + fmtBytesPerDay(disk.avg_daily_bytes_30d);
        } else {
          els.lifespanRateVal.title = "";
        }
      }

      if (els.lifespanTodayLabel) {
        els.lifespanTodayLabel.textContent = (!showBudgetBar && showEst && dev.ext4_total_written_bytes > 0)
          ? "建盘累计 / 今日写入"
          : "今日已写 / 实时速度";
      }
      if (els.lifespanInstantVs24h) {
        const tdParts = fmtBytesParts(calc.todayWritten);
        if (!showBudgetBar && showEst && dev.ext4_total_written_bytes > 0) {
          const extStr = fmtBytesTotal(dev.ext4_total_written_bytes);
          els.lifespanInstantVs24h.textContent = extStr + (disk ? " · 今日 " + tdParts.num + " " + tdParts.unit : "");
          els.lifespanInstantVs24h.title = "ext4 超级块跨重启累计 " + extStr + (dev.ext4_age_days >= 1 ? "（建盘约 " + Math.round(dev.ext4_age_days) + " 天）" : "");
        } else {
          els.lifespanInstantVs24h.textContent = disk
            ? tdParts.num + " " + tdParts.unit + " · " + fmtBytesPerSec(disk.write_bytes_per_sec)
            : "—";
          els.lifespanInstantVs24h.title = disk ? ("今日自然日累计写入 " + tdParts.num + " " + tdParts.unit + " · 当前实时写入 " + fmtBytesPerSec(disk.write_bytes_per_sec)) : "";
        }
      }

      if (els.lifespanBudgetLabel && els.lifespanBudgetVal) {
        if (showBudgetBar || !showEst) {
          if (dev.flash_ref && dev.flash_ref.nand_type) {
            els.lifespanBudgetLabel.textContent = "参考颗粒与容量";
            els.lifespanBudgetVal.textContent = dev.flash_ref.nand_type + (dev.size_bytes > 0 ? " · " + fmtBytesTotal(dev.size_bytes) : "");
            els.lifespanBudgetVal.title = formatFlashRefMeta(dev).tip;
          } else if (isSmart && dev.power_on_hours > 0) {
            els.lifespanBudgetLabel.textContent = "通电服役时长";
            els.lifespanBudgetVal.textContent = fmtHoursAsAge(dev.power_on_hours);
            els.lifespanBudgetVal.title = "累计通电 " + Number(dev.power_on_hours).toLocaleString("en-US") + " 小时";
          } else {
            els.lifespanBudgetLabel.textContent = dev.ext4_age_days >= 1 ? "系统盘容量 / 分区建盘" : "系统盘标称容量";
            const capStr = dev.size_bytes > 0 ? fmtBytesTotal(dev.size_bytes) : "—";
            els.lifespanBudgetVal.textContent = dev.ext4_age_days >= 1
              ? capStr + " · " + Math.round(dev.ext4_age_days) + " 天"
              : capStr;
            els.lifespanBudgetVal.title = dev.ext4_age_days >= 1
              ? "取自 ext4 超级块 s_mkfs_time（分区格式化或出厂系统镜像制作时间，可能早于设备购买/激活日期）"
              : "";
          }
        } else {
          els.lifespanBudgetLabel.textContent = calc.smartCalibrated ? "推算剩余可写额度" : "保守剩余可写额度";
          els.lifespanBudgetVal.textContent = "容量未知";
          els.lifespanBudgetVal.title = "";
        }
      }

      if (els.lifespanFootNote) {
        const footHtml = !showEst
          ? '当前展示系统盘硬件原始读数、官方备用块状态与真实累计写入量，全程只读采集。'
          : (calc.isExt4Est
            ? '当前已开启寿命估算（无 SMART 透传，按 ext4 累计写入与保守基准折算，监测越久越稳），随时可在 <button type="button" class="inline-link-btn" data-open-settings="lifespan">设置</button> 关闭。'
            : '当前已开启寿命年限估算（类似汽车表显动态续航，监测时间越长越接近真实，仅供日常运维参考），随时可在 <button type="button" class="inline-link-btn" data-open-settings="lifespan">设置</button> 关闭。');
        setHtmlIfChanged(els.lifespanFootNote, footHtml);
      }

      // 理性解读提示条：仅在硬件真实磨损偏高（>=80% / 0x09+）或固件预警/高危时温和展示，健康状态下隐藏保持清爽
      if (els.calmContextBanner) {
        const showCalm = showEst
          ? (calc.level === "warn" || calc.level === "crit" || calc.isOverNominal || (calc.usedPct != null && calc.usedPct >= 80))
          : (heroLevel === "warn" || heroLevel === "crit" || (!isExt4Est && (calc.isOverNominal || (calc.usedPct != null && calc.usedPct >= 80))));
        const smartNonWearWarn = Boolean(isSmart && !isExt4Est && heroLevel === "warn" && !calc.isOverNominal && (calc.usedPct == null || calc.usedPct < 80));
        els.calmContextBanner.hidden = !showCalm;
        els.calmContextBanner.className = "calm-context-banner" + (heroLevel === "crit" ? " crit-tone" : "");
        if (els.calmContextTitleText) {
          if (calc.isThermalCrit) {
            els.calmContextTitleText.textContent = "系统盘温度过高告警：照片与文件保存在独立存储池中；请尽快检查机箱散热风道与风扇";
          } else if (calc.level === "crit") {
            els.calmContextTitleText.textContent = "固件已触发紧急预寿命告警：请先放心，照片在独立存储池中；建议尽快做好系统配置与数据备份";
          } else if (isExt4Breaker && (!showEst || calc.usedPct == null || calc.usedPct < 80)) {
            els.calmContextTitleText.textContent = "系统盘 SMART 探测超时已自动熔断 24h：已停止下发 SMART 命令保护链路，当前由 ext4 实测追踪写入";
          } else if (isExt4Est) {
            els.calmContextTitleText.textContent = "理性看待「ext4 保守估算」：不同闪存工艺耐写余量不同，照片和文件保存在独立硬盘存储池中";
          } else if (smartNonWearWarn) {
            const wLbl = (dev.health && dev.health.level_label) || "状态关注";
            els.calmContextTitleText.textContent = "系统盘触发「" + wLbl + "」提示：照片和文件存在独立硬盘存储池中，请结合诊断详情留意";
          } else if (isSmart) {
            els.calmContextTitleText.textContent = "理性看待「系统盘磨损偏高」：标称寿命并非颗粒立刻报废红线，照片和文件存在独立硬盘存储池中";
          } else if (!isSmart && dev.pre_eol_info === 2) {
            els.calmContextTitleText.textContent = "理性看待「备用块预警 (EOL 0x02)」：并非立刻损坏，照片和文件在独立硬盘中；建议加强系统配置备份";
          } else if (calc.isOverNominal) {
            els.calmContextTitleText.textContent = "理性看待「超出标称」：备用块仍正常 ≠ 明天就会挂，照片和文件也在独立硬盘中";
          } else {
            els.calmContextTitleText.textContent = "理性看待「磨损偏高」：保守估值并非立刻损坏，照片和文件存在独立硬盘存储池中";
          }
        }
        if (els.calmPoint1Title) {
          els.calmPoint1Title.textContent = "1. 照片与文件物理隔离";
        }
        if (els.calmPoint1Text) {
          if (isExt4Est) {
            els.calmPoint1Text.innerHTML = "你的照片、影音与文档保存在<b>独立数据硬盘存储池</b>，系统盘仅承载系统与服务缓存，不会直接影响数据盘安全。";
          } else if (isSmart && (dev.kind === "nvme_sys" || dev.kind === "sata_sys")) {
            els.calmPoint1Text.innerHTML = "你的照片、影音与个人文件全部保存在<b>独立数据硬盘存储池</b>中，系统盘仅存放系统、日志与服务缓存，不会导致照片丢失。";
          } else {
            els.calmPoint1Text.innerHTML = "你的照片、影音与个人文件全部保存在<b>独立数据硬盘存储池</b>中，板载系统盘仅存放系统、日志与服务缓存，不会导致照片丢失。";
          }
        }
        if (els.calmPoint2Title) {
          if (calc.isThermalCrit) {
            els.calmPoint2Title.textContent = "2. 硬盘高温告警说明";
          } else if (calc.level === "crit") {
            els.calmPoint2Title.textContent = "2. 固件高危告警说明";
          } else if (isExt4Breaker && (!showEst || calc.usedPct == null || calc.usedPct < 80)) {
            els.calmPoint2Title.textContent = "2. SMART 超时自动熔断说明";
          } else if (smartNonWearWarn) {
            els.calmPoint2Title.textContent = "2. 当前预警项说明";
          } else if (!isSmart && dev.pre_eol_info === 2) {
            els.calmPoint2Title.textContent = "2. 备用块预警说明 (EOL 0x02)";
          } else {
            els.calmPoint2Title.textContent = "2. 保守估值 ≠ 明天就会挂";
          }
        }
        if (els.calmPoint2Text) {
          if (calc.isThermalCrit) {
            els.calmPoint2Text.innerHTML = "当前系统盘温度已超过安全高危阈值（" + escapeHtml(dev.temp_c > 0 ? dev.temp_c.toFixed(0) + " °C" : "高温") + "），可能引发过热降速或保护性掉盘；请检查风扇转速、防尘网与散热贴片。";
          } else if (calc.level === "crit") {
            if (!isSmart && dev.pre_eol_info === 3) {
              els.calmPoint2Text.innerHTML = "官方固件已上报<b>备用块严重不足 (<code>EOL 0x03</code>)</b>，代表颗粒可能进入只读保护或掉盘风险期；请优先导出系统配置与重要应用数据。";
            } else {
              els.calmPoint2Text.innerHTML = "官方 SMART 固件已上报<b>高危硬件告警</b>（如备用块不足、关键告警位或自检失败）；请立即备份系统配置与重要数据，避免继续重写入。";
            }
          } else if (isExt4Breaker && (!showEst || calc.usedPct == null || calc.usedPct < 80)) {
            els.calmPoint2Text.innerHTML = "该系统盘单次 <code>smartctl</code> 探测发生超时或传输异常，为防止触发桥接芯片总线复位，面板已自动熔断 24 小时不再重复探测，并无缝保留 ext4 累计写入与实时速率追踪。";
          } else if (isExt4Est) {
            els.calmPoint2Text.innerHTML = "该机型桥接无 SMART 透传，面板采用偏保守的 <b>" + state.enduranceFactor + "× 主机等效耐写</b>推算；可在上方切换 1500× / 3000× 参考不同颗粒余量。";
          } else if (smartNonWearWarn) {
            els.calmPoint2Text.innerHTML = escapeHtml((dev.health && dev.health.headline) || "当前系统盘存在温度、坏扇区或备用块关注项，并非磨损超限；建议结合下方硬件诊断持续观察。");
          } else if (isSmart) {
            els.calmPoint2Text.innerHTML = "SMART 百分比反映相对标称 TBW 的消耗进度，只要备用块仍健康且无媒体错误，短期内仍可正常服役；建议同步关注备用块变化。";
          } else if (dev.pre_eol_info === 2) {
            els.calmPoint2Text.innerHTML = "表示官方预留备用块已消耗 80%~90%，尚未进入紧急不可写阶段，但建议尽快排查下方高写入进程并做好系统配置备份。";
          } else {
            els.calmPoint2Text.innerHTML = "eMMC 的 <code>life_time</code> 仅代表相对厂商保守标称 P/E 的磨损进度；只要右侧「官方备用块红线」仍亮在正常档（<code>EOL 0x01</code>），颗粒通常仍可继续运行较长时间。";
          }
        }
        const isWearIssue = Boolean(calc.isOverNominal || (showEst && calc.usedPct != null && calc.usedPct >= 80));
        if (els.calmPoint3Title) {
          if (calc.isThermalCrit) {
            els.calmPoint3Title.textContent = "3. 散热与排查建议";
          } else if (!isWearIssue && (calc.level === "crit" || smartNonWearWarn || isExt4Breaker || (!isSmart && dev.pre_eol_info === 2))) {
            els.calmPoint3Title.textContent = "3. 排查与备份建议";
          } else {
            els.calmPoint3Title.textContent = "3. 客观面对偏高磨损";
          }
        }
        if (els.calmPoint3Text) {
          if (calc.isThermalCrit) {
            els.calmPoint3Text.innerHTML = "建议优先检查机箱风扇转速、防尘网积灰以及 M.2 / 硬盘散热贴片接触情况；高温持续期间可暂缓大体积转码或高负载写入，并做好重要配置备份。";
          } else if (!isWearIssue && (calc.level === "crit" || smartNonWearWarn || isExt4Breaker || (!isSmart && dev.pre_eol_info === 2))) {
            els.calmPoint3Text.innerHTML = "当前告警并非由长期累积磨损触发，建议结合下方「硬件诊断」与「系统盘」进程排行定位异常诱因，并坚持将关键系统配置与个人重要数据做多份异地备份。";
          } else {
            els.calmPoint3Text.innerHTML = "普通家用 NAS 仅使用 1～3 年就出现高磨损，多由系统服务整包升级、高频日志或数据库落盘引发，<b>确实属于偏异常的写入消耗</b>。建议结合下方「历史累计」与「系统盘」进程排行观察写入来源，并坚持多份异地备份习惯。";
          }
        }
      }

      // 右侧上卡：JEDEC 寄存器硬件体检（支持原生 eMMC / NVMe & SATA SMART / Z425 USB 桥接 ext4）
      if (isExt4Est) {
        if (els.regDiagTitle) els.regDiagTitle.textContent = "系统盘底层监测口径（桥接适配）";
        if (els.regDiagSub) els.regDiagSub.textContent = isExt4Breaker ? "ext4 超级块 · SMART 探测已熔断" : "ext4 超级块 · 无 EXT_CSD 透传";
        if (els.regDiagBadge) {
          const estTone = (isExt4Breaker || (showEst && calc.usedPct != null && calc.usedPct >= 80)) ? "warn" : "brand";
          els.regDiagBadge.className = "diag-pill " + estTone;
          els.regDiagBadge.textContent = isExt4Breaker ? "SMART 探测已熔断" : (showEst ? "ext4 超级块估算" : "ext4 实测追踪");
        }
        const extParts = dev.ext4_partitions || [];
        if (els.regWearHost) {
          if (extParts.length) {
            setHtmlIfChanged(els.regWearHost,
              '<div class="ext4-part-list">' +
                extParts.slice(0, 3).map((ep) => {
                  const mount = ep.mount_point || ep.device;
                  const share = Math.min(100, Math.max(0, Number(ep.share_percent) || 0));
                  const barTone = share >= 80 ? "amber" : "ok";
                  return (
                    '<div class="ext4-part-item">' +
                      '<div class="ext4-part-row">' +
                        '<span class="ext4-part-name" title="' + escapeHtml(ep.device + " " + mount) + '">' + escapeHtml(mount) + '<span class="ext4-part-dev">(' + escapeHtml(ep.device) + ")</span></span>" +
                        '<span class="ext4-part-val">' + escapeHtml(fmtBytesTotal(ep.lifetime_bytes)) + '<span class="ext4-part-share">(' + share.toFixed(1) + "%)</span></span>" +
                      "</div>" +
                      '<div class="budget-rail"><div class="budget-fill ' + barTone + '" style="width:' + Math.max(2, share).toFixed(1) + '%"></div></div>' +
                    "</div>"
                  );
                }).join("") +
              "</div>"
            );
          } else {
            setHtmlIfChanged(els.regWearHost, '<div class="empty-inline">已通过 ext4 超级块统计跨重启累计写入</div>');
          }
        }
        if (els.regEolHost) {
          const ageTxt = dev.ext4_age_days >= 1 ? " · 建盘约 " + Math.round(dev.ext4_age_days) + " 天" : "";
          setHtmlIfChanged(els.regEolHost,
            '<div class="eol-head">' +
              '<span class="life-title-wrap">' +
                '<span class="life-name">监测模式</span>' +
                '<span class="reg-chip">无 SMART / EXT_CSD</span>' +
              "</span>" +
              '<span class="eol-head-sub">USB / SATA 桥接自动适配</span>' +
            "</div>" +
            '<div class="eol-tray cols-2">' +
              '<div class="eol-slot s-brand active">' +
                '<div class="eol-slot-top"><span class="eol-slot-name"><span class="eol-led"></span>ext4 超级块实测</span><span class="eol-slot-hex">ACTIVE</span></div>' +
                '<span class="eol-slot-sub" title="取自主力 ext4 分区超级块 s_mkfs_time（分区格式化或出厂系统镜像构建时间，可能早于设备购买/激活日期）">跨重启累计 ' + escapeHtml(fmtBytesTotal(dev.ext4_total_written_bytes) + ageTxt) + "</span>" +
              "</div>" +
              '<div class="eol-slot' + (isExt4Breaker ? " s-warn active" : "") + '">' +
                '<div class="eol-slot-top"><span class="eol-slot-name"><span class="eol-led"></span>' + (isExt4Breaker ? "SMART 探测熔断" : "原生寄存器透传") + '</span><span class="eol-slot-hex">' + (isExt4Breaker ? "24H" : "N/A") + "</span></div>" +
                '<span class="eol-slot-sub">' + (isExt4Breaker ? "单次探测超时已避让，防止链路复位" : "桥接芯片未暴露 life_time / pre_eol") + "</span>" +
              "</div>" +
            "</div>" +
            '<p class="eol-summary">' + (isExt4Breaker
              ? "单次 SMART 探测超时已自动熔断 24 小时保护磁盘，当前已自动回退至 ext4 超级块跨重启累计写入追踪。"
              : (showEst
                ? "该机型通过桥接控制器挂载系统盘，内核无法直读原生 eMMC 寄存器，已自动切换为 ext4 超级块跨重启累计写入推算。"
                : "该机型通过桥接控制器挂载系统盘，内核无法直读原生 eMMC 寄存器，已自动切换为 ext4 超级块跨重启累计写入实测追踪。")) + "</p>"
          );
        }
      } else if (isSmart) {
        const isATASmart = dev.kind === "sata_sys" || dev.kind === "emmc_sata_bridge" || (dev.health && dev.health.source === "ata_smart");
        const unavailLbl = (dev.health && dev.health.level_label) || "待授权";
        const unavailDesc = (dev.health && dev.health.headline) || "当前未获取底层 SMART 读数，请确认 Compose 已开启 privileged: true";
        const protoSub = dev.smart_available
          ? (isATASmart ? "ATA " + (dev.raw_pre_eol_info || "SMART") : "NVMe " + (dev.raw_pre_eol_info || "SMART"))
          : unavailLbl;
        if (els.regDiagTitle) els.regDiagTitle.textContent = "系统盘 SMART 硬件体检";
        if (els.regDiagSub) els.regDiagSub.textContent = protoSub;
        const usedP = dev.health && dev.health.used_percent >= 0 ? dev.health.used_percent : null;
        if (els.regDiagBadge) {
          const bTone = lvl === "crit" ? "crit" : lvl === "warn" ? "warn" : (usedP != null && usedP >= 60 ? "amber" : lvl === "ok" ? "ok" : "unknown");
          els.regDiagBadge.className = "diag-pill " + bTone;
          els.regDiagBadge.textContent = usedP != null
            ? ("已用 " + usedP + "%" + (dev.temp_c > 0 ? " · " + dev.temp_c.toFixed(0) + "°C" : ""))
            : (dev.smart_available ? (EOL_SHORT[lvl] || "正常") : unavailLbl);
        }
        if (els.regWearHost) {
          if (dev.smart_available && usedP != null) {
            const uTone = usedP >= 100 ? "crit" : usedP >= 80 ? "warn" : usedP >= 60 ? "amber" : "ok";
            let row2 = "";
            if (dev.available_spare != null) {
              const sp = Math.min(100, Math.max(0, Number(dev.available_spare)));
              const spTone = sp <= 10 ? "crit" : sp <= 20 ? "warn" : "ok";
              row2 = renderSmartMeterRow(
                "备用闪存块",
                "SPARE",
                sp,
                spTone,
                sp + "%",
                sp <= 20 ? "余量偏低" : "余量充裕",
                "SMART 可用备用闪存块（Available Spare）",
                "反映用于坏块替换的预留空间余量，越高越健康；低于 20% 建议密切关注。"
              );
            } else {
              row2 = renderSmartMeterRow(
                "累计写入量",
                "WRITTEN",
                Math.min(100, usedP),
                uTone,
                fmtBytesTotal(dev.total_written_bytes),
                dev.temp_c > 0 ? ("当前 " + dev.temp_c.toFixed(0) + " °C") : "",
                "SMART 主机累计写入量",
                "由硬盘控制器统计的历史累计写入总量，可用于校准 TBW 消耗速度。"
              );
            }
            setHtmlIfChanged(els.regWearHost,
              renderSmartMeterRow(
                "已用标称寿命",
                isATASmart ? "WEAR" : "USED",
                Math.min(100, usedP),
                uTone,
                usedP + "%",
                "余 " + Math.max(0, 100 - usedP) + "%",
                "SMART 标称寿命已用百分比",
                "反映相对厂商标称耐写度（TBW）的已消耗比例，0% 为全新，100% 为达到标称上限。"
              ) +
              row2 +
              '<div class="precision-ruler no-overflow"><div class="precision-ruler-main"><span>0%</span><span>20%</span><span>40%</span><span>60%</span><span>80%</span><span>100%</span></div></div>'
            );
          } else if (dev.smart_available) {
            setHtmlIfChanged(els.regWearHost, '<div class="empty-inline">该盘 SMART 未暴露磨损百分比属性</div>');
          } else {
            setHtmlIfChanged(els.regWearHost, '<div class="empty-inline">' + escapeHtml(unavailDesc) + "</div>");
          }
        }
        if (els.regEolHost) {
          const sparePart = dev.available_spare != null ? "备用块 " + dev.available_spare + "%" : "";
          const tempPart = dev.temp_c > 0 ? "温度 " + dev.temp_c.toFixed(0) + " °C" : "";
          const headline = (dev.health && dev.health.headline) || [sparePart, tempPart].filter(Boolean).join(" · ") || "等待 SMART 自检读数";
          const smartStages = [
            { key: "ok", hex: "PASS", name: "健康正常", sub: "无关键告警", cls: "s-ok" },
            { key: "warn", hex: "WARN", name: "建议关注", sub: "磨损/温升/坏块", cls: "s-warn" },
            { key: "crit", hex: "CRIT", name: "高危告警", sub: "请立即备份", cls: "s-crit" },
          ];
          setHtmlIfChanged(els.regEolHost,
            '<div class="eol-head">' +
              '<span class="life-title-wrap"><span class="life-name">SMART 固件综合判定</span><span class="reg-chip">' + escapeHtml(protoSub) + "</span></span>" +
              '<span class="eol-head-sub">三级健康状态</span>' +
            "</div>" +
            '<div class="eol-tray">' +
              smartStages.map((s) => (
                '<div class="eol-slot ' + s.cls + (dev.smart_available && lvl === s.key ? " active" : "") + '">' +
                  '<div class="eol-slot-top"><span class="eol-slot-name"><span class="eol-led"></span>' + escapeHtml(s.name) + '</span><span class="eol-slot-hex">' + s.hex + "</span></div>" +
                  '<span class="eol-slot-sub">' + escapeHtml(s.sub) + "</span>" +
                "</div>"
              )).join("") +
            "</div>" +
            '<p class="eol-summary">' + escapeHtml(dev.smart_available ? headline : unavailDesc) + "</p>"
          );
        }
      } else {
        // 原生 eMMC：JEDEC EXT_CSD 267~269 硬件体检合并大卡（风格 2 刻痕光轨 + pre_eol 三段托盘）
        if (els.regDiagTitle) els.regDiagTitle.textContent = "JEDEC 寄存器硬件体检";
        if (els.regDiagSub) els.regDiagSub.textContent = "EXT_CSD 267~269";
        if (els.regDiagBadge) {
          const wTone = lifeTierTone(worstTyp);
          els.regDiagBadge.className = "diag-pill " + wTone;
          if (worstTyp >= 11) els.regDiagBadge.textContent = "超标称 0x0B";
          else if (worstTyp >= 9) els.regDiagBadge.textContent = "最高 " + worstTyp + " 档 · 警戒";
          else if (worstTyp >= 7) els.regDiagBadge.textContent = "最高 " + worstTyp + " 档 · 后半程";
          else if (worstTyp >= 1) els.regDiagBadge.textContent = "最高 " + worstTyp + " 档 · 充裕";
          else els.regDiagBadge.textContent = "暂无读数";
        }
        if (els.regWearHost) {
          setHtmlIfChanged(els.regWearHost,
            renderLifeMeterRow(
              "高速缓存区 (A)",
              "TYPE_A",
              dev.life_time_typ_a,
              "TYPE_A · SLC 高速缓存区",
              "负责承接突发小文件随机写入，通常比主存区更先进入高磨损档位。"
            ) +
            renderLifeMeterRow(
              "主存储区 (B)",
              "TYPE_B",
              dev.life_time_typ_b,
              "TYPE_B · MLC/TLC 主存区",
              "存放系统镜像、配置与日志主体的核心闪存存储区。"
            ) +
            '<div class="precision-ruler">' +
              '<div class="precision-ruler-main"><span>0%</span><span>20%</span><span>40%</span><span>60%</span><span>80%</span><span>100%</span></div>' +
              "<span></span>" +
              '<span class="precision-ruler-ov">超标称</span>' +
            "</div>"
          );
        }
        if (els.regEolHost) {
          setHtmlIfChanged(els.regEolHost, renderPreEolTray(Number(dev.pre_eol_info), dev.raw_pre_eol_info, worstTyp));
        }
      }
    } else {
      const showEstEmpty = isLifespanEstimateEnabled();
      if (els.enduranceWrap) els.enduranceWrap.hidden = !showEstEmpty;
      if (els.lifespanPanelTitle) els.lifespanPanelTitle.textContent = showEstEmpty ? "系统盘寿命估算" : "系统盘硬件健康";
      if (els.smartCalibBadge) els.smartCalibBadge.hidden = true;
      if (els.calmContextBanner) els.calmContextBanner.hidden = true;
      if (els.lifespanBudgetBox) els.lifespanBudgetBox.hidden = true;
      if (els.lifespanRateLabel) els.lifespanRateLabel.textContent = "长期稳定日均写入";
      if (els.lifespanTodayLabel) els.lifespanTodayLabel.textContent = "今日已写 / 实时速度";
      if (els.lifespanBudgetLabel) els.lifespanBudgetLabel.textContent = showEstEmpty ? "介质规格 / 额度" : "参考颗粒与容量";
      if (els.lifespanDevTag) els.lifespanDevTag.textContent = "未发现设备";
      if (els.lifespanRingHost) setHtmlIfChanged(els.lifespanRingHost, lifespanRingSvg(null, "unknown", false, true));
      if (els.lifespanBasisKicker) els.lifespanBasisKicker.textContent = showEstEmpty ? "等待检测到系统盘后开始预估" : "等待检测到系统盘硬件读数";
      if (els.lifespanRemainTime) {
        els.lifespanRemainTime.textContent = "未检测设备";
        els.lifespanRemainTime.className = "lifespan-big unknown";
      }
      if (els.lifespanAdjustBadge) {
        els.lifespanAdjustBadge.textContent = "请检查 pid: host 与 privileged: true";
        els.lifespanAdjustBadge.className = "lifespan-adj-badge unknown";
      }
      if (els.lifespanInstantHint) els.lifespanInstantHint.textContent = "排查项：1）确认页头版本为最新；2）Compose 开启 pid: host 与 privileged: true；3）下方物理硬盘可核对系统盘";
      if (els.lifespanRateVal) {
        els.lifespanRateVal.textContent = "—";
        els.lifespanRateVal.title = "";
      }
      if (els.lifespanInstantVs24h) {
        els.lifespanInstantVs24h.textContent = "—";
        els.lifespanInstantVs24h.title = "";
      }
      if (els.lifespanBudgetVal) {
        els.lifespanBudgetVal.textContent = "—";
        els.lifespanBudgetVal.title = "";
      }
      if (els.lifespanFootNote) {
        setHtmlIfChanged(
          els.lifespanFootNote,
          showEstEmpty
            ? "主预估基于偏保守的标称耐写基准与累计日均写入平滑计算（并非颗粒立刻报废红线），仅供日常运维参考。"
            : "当前仅展示硬件原始读数与真实累计写入量，全程只读采集。"
        );
      }

      if (els.regDiagTitle) els.regDiagTitle.textContent = "JEDEC 寄存器硬件体检";
      if (els.regDiagSub) els.regDiagSub.textContent = "EXT_CSD 267~269";
      if (els.regDiagBadge) {
        els.regDiagBadge.className = "diag-pill unknown";
        els.regDiagBadge.textContent = "未检测";
      }
      if (els.regWearHost) setHtmlIfChanged(els.regWearHost, '<div class="empty-inline">未发现板载 eMMC 或已挂载系统盘</div>');
      if (els.regEolHost) setHtmlIfChanged(els.regEolHost, renderPreEolTray(0, "—", 0));
    }

    // 右侧下卡：统一系统盘写入遥测与日写负荷（与左侧 ext4/24h 口径严格对齐）
    if (disk) {
      const parts24 = fmtMiBParts(disk.write_mib_24h);
      if (els.statWrite24Val) els.statWrite24Val.textContent = parts24.num;
      if (els.statWrite24Unit) els.statWrite24Unit.textContent = parts24.unit;
      const winSec = Number(disk.sample_window_seconds) || 0;
      const isShortWin = winSec > 0 && winSec < 20 * 3600;
      if (els.statWrite24Title) {
        els.statWrite24Title.textContent = isShortWin ? "已监测累计写入" : "近 24 小时写入量";
      }
      if (els.partMode24hBtn) {
        els.partMode24hBtn.textContent = isShortWin ? "已测写入" : "24h 写入";
      }
      let winLabel = "完整 24h";
      if (winSec > 0 && winSec < 23 * 3600) {
        if (winSec < 60) winLabel = "已录 " + Math.max(1, Math.round(winSec)) + "秒";
        else if (winSec < 3600) winLabel = "已录 " + Math.round(winSec / 60) + "分";
        else winLabel = "已录 " + (winSec / 3600).toFixed(1) + "h";
      } else if (winSec <= 0) {
        winLabel = "刚启动";
      }
      if (els.statWriteRateHint) {
        els.statWriteRateHint.textContent = winLabel + " · " + fmtBytesPerSec(disk.write_bytes_per_sec) + " · " + fmtIops(disk.iops);
      }
      if (els.statWriteSpark) {
        els.statWriteSpark.innerHTML = miniAreaSparkSvg((disk.series || []).map((p) => Number(p.bps) || 0), "var(--spark-stroke)");
      }

      const localDwpd = disk.dwpd_24h;
      const ext4DailyAvg = Number(dev && dev.ext4_daily_avg_bytes) || 0;
      const ext4Dwpd = (dev && ext4DailyAvg > 0 && Number(dev.size_bytes) > 0)
        ? (ext4DailyAvg / Number(dev.size_bytes))
        : null;
      const useExt4Primary = Boolean(isShortWin && ext4Dwpd != null);
      const shownDwpd = useExt4Primary ? ext4Dwpd : localDwpd;
      const dMeta = dwpdToneAndLabel(shownDwpd);

      if (els.statDwpdBadge) {
        els.statDwpdBadge.textContent = dMeta.label;
        els.statDwpdBadge.className = "diag-pill sm " + dMeta.tone;
      }
      if (els.statDwpdVal) {
        els.statDwpdVal.textContent = fmtDwpdCompact(shownDwpd);
        els.statDwpdVal.className = "telemetry-dwpd-val " + dMeta.tone;
      }
      if (els.statDwpdSub) {
        if (shownDwpd == null) {
          els.statDwpdSub.textContent = winSec < 60 && dev && Number(dev.size_bytes) > 0
            ? "采样建立基线中（满 1 分钟计算）"
            : "容量未知";
          els.statDwpdSub.title = "";
        } else if (useExt4Primary) {
          const localPart = localDwpd != null ? (" · 实时折算 " + fmtDwpdCompact(localDwpd)) : " · 本地基线建立中";
          els.statDwpdSub.textContent = "建盘日均 " + ext4Dwpd.toFixed(2) + "×/天" + localPart;
          els.statDwpdSub.title = "基于主力 ext4 分区建盘日均写入 ÷ 系统盘总容量；本地采样满 24h 后自动切换为 24h 实测负荷";
        } else {
          const extPart = ext4Dwpd != null ? (" · 建盘日均 " + fmtDwpdCompact(ext4Dwpd)) : "";
          const basisStr = disk.dwpd_extrapolated ? "短窗折算日均" : "近 24h 实测";
          els.statDwpdSub.textContent = basisStr + " " + shownDwpd.toFixed(2) + "×/天" + extPart;
          els.statDwpdSub.title = "DWPD（每日全盘写入倍数）：" + shownDwpd.toFixed(3) + "×";
        }
      }
    } else {
      if (els.statWrite24Title) els.statWrite24Title.textContent = "近 24 小时写入量";
      if (els.statWrite24Val) els.statWrite24Val.textContent = "—";
      if (els.statWrite24Unit) els.statWrite24Unit.textContent = "";
      if (els.statWriteRateHint) els.statWriteRateHint.textContent = "等待 /proc";
      if (els.statWriteSpark) els.statWriteSpark.innerHTML = "";
      if (els.statDwpdBadge) {
        els.statDwpdBadge.textContent = "待采样";
        els.statDwpdBadge.className = "diag-pill sm unknown";
      }
      if (els.statDwpdVal) {
        els.statDwpdVal.textContent = "—";
        els.statDwpdVal.className = "telemetry-dwpd-val unknown";
      }
      if (els.statDwpdSub) {
        els.statDwpdSub.textContent = "等待 /proc/diskstats";
        els.statDwpdSub.title = "";
      }
    }
  }

  // ---------- Row 2: 多系列面积折线图 + Grafana 风格 Last/Mean/Max 统计表 ----------

  function getActiveDiskGroup() {
    const list = state.diskIO || [];
    if (!list.length) return null;
    const groups = [];
    let cur = null;
    list.forEach((d) => {
      if (d.kind === "disk") {
        cur = { disk: d, parts: [] };
        groups.push(cur);
      } else if (cur) {
        cur.parts.push(d);
      }
    });
    if (!groups.length) return null;
    if (state.currentDevice) {
      return groups.find((g) => g.disk.device === state.currentDevice) || null;
    }
    return groups[0];
  }

  function niceMax(val) {
    if (!val || val <= 0) return 10;
    const exp = Math.pow(10, Math.floor(Math.log10(val)));
    const f = val / exp;
    let nice = 10;
    if (f <= 1.2) nice = 1.2;
    else if (f <= 1.5) nice = 1.5;
    else if (f <= 2) nice = 2;
    else if (f <= 2.5) nice = 2.5;
    else if (f <= 3) nice = 3;
    else if (f <= 4) nice = 4;
    else if (f <= 5) nice = 5;
    else if (f <= 6) nice = 6;
    else if (f <= 8) nice = 8;
    return nice * exp;
  }

  function fmtAxisTick(v, unitType) {
    if (unitType === "tier") return String(Math.round(v));
    if (unitType === "pct") return Math.round(v) + "%";
    if (unitType === "iops") {
      if (v === 0) return "0";
      return v >= 100 ? v.toFixed(0) : v.toFixed(1).replace(/\.0$/, "");
    }
    if (v === 0) return "0 B/s";
    if (v >= 1e9) return (v / 1e9).toFixed(1).replace(/\.0$/, "") + " GB/s";
    if (v >= 1e6) return (v / 1e6).toFixed(1).replace(/\.0$/, "") + " MB/s";
    if (v >= 1e3) return (v / 1e3).toFixed(1).replace(/\.0$/, "") + " KB/s";
    return Math.round(v) + " B/s";
  }

  function fmtSeriesVal(v, unitType) {
    if (v == null || Number.isNaN(v)) return "—";
    if (unitType === "tier") return "第 " + v + " 档";
    if (unitType === "pct") return v.toFixed(1) + "%";
    if (unitType === "iops") return v.toFixed(1) + " 次/秒";
    return fmtBytesPerSec(v);
  }

  function renderTimeSeriesCard(opts) {
    const { key, chartHost, legendHost, tableWrap, series, unitType, windowBadge, badgeText, thresholds, yFixedMax, ariaLabel } = opts;
    if (!chartHost) return;

    const validSeries = (series || []).filter((s) => s.points && s.points.length >= 2);
    if (!validSeries.length) {
      dismissTooltipIfIn(chartHost);
      chartHost.innerHTML = '<div class="empty-inline">等待更多采样点生成趋势曲线…</div>';
      if (legendHost) legendHost.innerHTML = "";
      if (tableWrap) tableWrap.innerHTML = "";
      if (windowBadge) windowBadge.textContent = "等待数据";
      return;
    }

    const isolatedName = state.isolatedSeries[key];
    const visibleSeries = isolatedName
      ? validSeries.filter((s) => s.name === isolatedName)
      : validSeries;
    const drawSeries = visibleSeries.length ? visibleSeries : validSeries;

    const basePts = drawSeries[0].points;
    const n = basePts.length;
    if (windowBadge && badgeText) {
      windowBadge.textContent = badgeText;
    } else if (windowBadge && n >= 2) {
      const spanSec = Math.max(0, Math.round((new Date(basePts[n - 1].t) - new Date(basePts[0].t)) / 1000));
      windowBadge.textContent = spanSec >= 60 ? "近 " + Math.round(spanSec / 60) + " 分钟" : "近 " + spanSec + " 秒";
    }

    const isCompact = Boolean(opts.compact);
    const W = isCompact ? 460 : 640;
    const H = isCompact ? 188 : 206;
    const padL = unitType === "tier" ? 36 : unitType === "pct" ? 44 : (isCompact ? 58 : 64);
    const padR = 14;
    const padT = 14;
    const padB = 24;
    const plotW = W - padL - padR;
    const plotH = H - padT - padB;

    let rawMax = 0;
    drawSeries.forEach((s) => s.points.forEach((p) => { if (p.val > rawMax) rawMax = p.val; }));
    const yMax = yFixedMax != null ? yFixedMax : niceMax(rawMax);
    const ySteps = unitType === "tier" ? [0, 3, 6, 9, 12] : [0, 0.25, 0.5, 0.75, 1].map((r) => yMax * r);

    let gridSvg = "";
    ySteps.forEach((val, idx) => {
      const ratio = val / (yMax || 1);
      const y = padT + plotH * (1 - ratio);
      gridSvg += '<line class="' + (idx === 0 ? "chart-axis-line" : "chart-gridline") + '" x1="' + padL + '" y1="' + y.toFixed(1) + '" x2="' + (W - padR) + '" y2="' + y.toFixed(1) + '"/>';
      gridSvg += '<text class="chart-tick" x="' + (padL - 8) + '" y="' + (y + 3.5).toFixed(1) + '" text-anchor="end">' + escapeHtml(fmtAxisTick(val, unitType)) + "</text>";
    });

    // 垂直时间网格线
    const isDateAxis = unitType === "tier" || opts.xFormat === "date";
    const spanMs = n >= 2 ? Math.abs(new Date(basePts[n - 1].t).getTime() - new Date(basePts[0].t).getTime()) : 0;
    const xTickCount = Math.min(isCompact ? 4 : 6, n);
    let lastTickLbl = "";
    for (let i = 0; i < xTickCount; i++) {
      const idx = Math.round((i / Math.max(1, xTickCount - 1)) * (n - 1));
      const x = padL + (idx / Math.max(1, n - 1)) * plotW;
      gridSvg += '<line class="chart-gridline" x1="' + x.toFixed(1) + '" y1="' + padT + '" x2="' + x.toFixed(1) + '" y2="' + (padT + plotH) + '"/>';
      let lbl = "";
      if (isDateAxis) {
        lbl = spanMs > 0 && spanMs < 36 * 3600 * 1000
          ? fmtShortDate(basePts[idx].t) + " " + fmtClock(basePts[idx].t).slice(0, 5)
          : fmtShortDate(basePts[idx].t);
      } else {
        lbl = spanMs > 0 && spanMs < 180 * 1000
          ? fmtClock(basePts[idx].t)
          : fmtClock(basePts[idx].t).slice(0, 5);
      }
      if (lbl && lbl !== lastTickLbl) {
        lastTickLbl = lbl;
        const anchor = i === 0 ? "start" : i === xTickCount - 1 ? "end" : "middle";
        gridSvg += '<text class="chart-tick" x="' + x.toFixed(1) + '" y="' + (H - 5) + '" text-anchor="' + anchor + '">' + escapeHtml(lbl) + "</text>";
      }
    }

    if (thresholds && thresholds.length) {
      thresholds.forEach((th) => {
        const y = padT + plotH * (1 - th.val / yMax);
        gridSvg += '<line class="chart-ref-line" x1="' + padL + '" y1="' + y.toFixed(1) + '" x2="' + (W - padR) + '" y2="' + y.toFixed(1) + '" stroke="' + th.color + '"/>';
        gridSvg += '<text class="chart-ref-label" x="' + (W - padR - 4) + '" y="' + (y - 4).toFixed(1) + '" text-anchor="end" fill="' + th.color + '">' + escapeHtml(th.label) + "</text>";
      });
    }

    let pathsSvg = "";
    drawSeries.forEach((s) => {
      const len = s.points.length;
      const coords = s.points.map((p, i) => {
        const x = padL + (i / Math.max(1, len - 1)) * plotW;
        const y = padT + plotH * (1 - Math.min(1, Math.max(0, p.val / yMax)));
        return [x, y];
      });
      const dLine = coords.map((c, i) => (i === 0 ? "M" : "L") + c[0].toFixed(1) + " " + c[1].toFixed(1)).join(" ");
      const dArea = dLine + " L " + (padL + plotW).toFixed(1) + " " + (padT + plotH).toFixed(1) + " L " + padL + " " + (padT + plotH).toFixed(1) + " Z";
      pathsSvg += '<path d="' + dArea + '" fill="' + s.color + '" opacity="' + (s.isPrimary ? "0.14" : "0.09") + '"></path>';
      pathsSvg += '<path d="' + dLine + '" fill="none" stroke="' + s.color + '" stroke-width="' + (s.isPrimary ? "2" : "1.5") + '" stroke-linecap="round" stroke-linejoin="round"></path>';
    });

    const svgId = "ts-svg-" + key;
    const wasChartFocused = Boolean(document.activeElement && chartHost.contains(document.activeElement));
    const focusedLegendName = (legendHost && document.activeElement && legendHost.contains(document.activeElement))
      ? document.activeElement.getAttribute("data-series-name")
      : null;
    chartHost.innerHTML =
      '<div class="svg-chart-wrap">' +
        '<svg class="svg-chart" id="' + svgId + '" viewBox="0 0 ' + W + " " + H + '" role="img" aria-label="' + escapeHtml(ariaLabel) + '" tabindex="0">' +
          gridSvg +
          pathsSvg +
          '<line class="crosshair-line" data-role="crosshair" x1="0" y1="' + padT + '" x2="0" y2="' + (padT + plotH) + '" visibility="hidden"></line>' +
          '<g data-role="focus-dots"></g>' +
          '<rect class="chart-hit-rect" data-role="hit" x="' + padL + '" y="' + padT + '" width="' + plotW + '" height="' + plotH + '"></rect>' +
        "</svg>" +
      "</div>";

    // Grafana 风格 Legend Table：Name | Last | Mean | Max
    if (legendHost) {
      const rowsHtml = validSeries.map((s) => {
        const vals = s.points.map((p) => p.val);
        const last = vals[vals.length - 1];
        const sum = vals.reduce((a, b) => a + b, 0);
        const mean = sum / vals.length;
        const max = Math.max(...vals);
        const dimmed = isolatedName && isolatedName !== s.name ? " is-dimmed" : "";
        return (
          '<tr class="legend-row' + dimmed + '" data-series-name="' + escapeHtml(s.name) + '" tabindex="0" role="button" aria-pressed="' + String(isolatedName === s.name) + '" title="点击单独高亮或恢复全部曲线">' +
            '<td><span class="legend-name-cell"><span class="legend-stroke" style="background:' + s.color + '"></span>' + escapeHtml(s.name) + "</span></td>" +
            "<td>" + escapeHtml(fmtSeriesVal(last, unitType)) + "</td>" +
            (unitType === "tier" ? "" : '<td class="col-mean">' + escapeHtml(fmtSeriesVal(mean, unitType)) + "</td>") +
            "<td>" + escapeHtml(fmtSeriesVal(max, unitType)) + "</td>" +
          "</tr>"
        );
      }).join("");

      legendHost.innerHTML =
        '<table class="legend-table"><thead><tr><th>曲线</th><th>最新</th>' +
        (unitType === "tier" ? "" : '<th class="col-mean">均值</th>') +
        "<th>峰值</th></tr></thead><tbody>" + rowsHtml + "</tbody></table>";

      legendHost.querySelectorAll("[data-series-name]").forEach((tr) => {
        const toggleSeries = () => {
          const name = tr.getAttribute("data-series-name");
          state.isolatedSeries[key] = state.isolatedSeries[key] === name ? null : name;
          renderTimeSeriesCard(opts);
        };
        tr.addEventListener("click", toggleSeries);
        tr.addEventListener("keydown", (e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            toggleSeries();
          }
        });
        if (focusedLegendName && tr.getAttribute("data-series-name") === focusedLegendName) {
          tr.focus({ preventScroll: true });
        }
      });
    }

    if (tableWrap) {
      tableWrap.innerHTML =
        '<table class="data-table"><thead><tr><th>序列</th><th>最新</th><th>均值</th><th>峰值</th></tr></thead><tbody>' +
        validSeries.map((s) => {
          const vals = s.points.map((p) => p.val);
          const last = vals[vals.length - 1];
          const mean = vals.reduce((a, b) => a + b, 0) / vals.length;
          const max = Math.max(...vals);
          const meanStr = unitType === "tier" ? mean.toFixed(1) + " 档" : fmtSeriesVal(mean, unitType);
          return "<tr><td>" + escapeHtml(s.name) + "</td><td>" + escapeHtml(fmtSeriesVal(last, unitType)) + "</td><td>" + escapeHtml(meanStr) + "</td><td>" + escapeHtml(fmtSeriesVal(max, unitType)) + "</td></tr>";
        }).join("") +
        "</tbody></table>";
    }

    // 交互十字准线
    const svgEl = document.getElementById(svgId);
    if (!svgEl) return;
    const hit = svgEl.querySelector('[data-role="hit"]');
    const line = svgEl.querySelector('[data-role="crosshair"]');
    const dots = svgEl.querySelector('[data-role="focus-dots"]');
    if (!hit || !line || !dots) return;

    let keyIdx = n - 1;
    const renderAt = (idx, clientX, clientY) => {
      const clamped = Math.max(0, Math.min(n - 1, idx));
      keyIdx = clamped;
      const x = padL + (clamped / Math.max(1, n - 1)) * plotW;
      line.setAttribute("x1", x.toFixed(1));
      line.setAttribute("x2", x.toFixed(1));
      line.setAttribute("visibility", "visible");

      let dotsHtml = "";
      let ttRows = "";
      drawSeries.forEach((s) => {
        const pt = s.points[Math.min(clamped, s.points.length - 1)];
        const val = pt ? pt.val : 0;
        const y = padT + plotH * (1 - Math.min(1, Math.max(0, val / yMax)));
        dotsHtml += '<circle class="chart-focus-ring" cx="' + x.toFixed(1) + '" cy="' + y.toFixed(1) + '" r="3.8" stroke="' + s.color + '"></circle>';
        ttRows +=
          '<div class="tt-row">' +
            '<span class="tt-key"><span class="tt-swatch" style="background:' + s.color + '"></span>' + escapeHtml(s.name) + "</span>" +
            '<span class="tt-val">' + escapeHtml(fmtSeriesVal(val, unitType)) + "</span>" +
          "</div>";
      });
      dots.innerHTML = dotsHtml;

      const tStr = isDateAxis ? fmtDateTime(basePts[clamped].t) : fmtClock(basePts[clamped].t);
      const html = '<div class="tt-head">' + escapeHtml(tStr || "#" + (clamped + 1)) + "</div>" + ttRows;
      if (clientX != null && clientY != null) showTooltip(clientX, clientY, html, chartHost);
      else {
        const r = svgEl.getBoundingClientRect();
        showTooltip(r.left + (x / W) * r.width, r.top + 30, html, chartHost);
      }
    };

    const clear = () => {
      if (state.activeHoverChart && state.activeHoverChart.key === key) state.activeHoverChart = null;
      line.setAttribute("visibility", "hidden");
      dots.innerHTML = "";
      hideTooltip();
    };

    hit.addEventListener("pointermove", (e) => {
      const r = svgEl.getBoundingClientRect();
      const svgX = ((e.clientX - r.left) / r.width) * W;
      const ratio = Math.max(0, Math.min(1, (svgX - padL) / plotW));
      const idx = Math.round(ratio * (n - 1));
      state.activeHoverChart = { key, idx, clientX: e.clientX, clientY: e.clientY };
      renderAt(idx, e.clientX, e.clientY);
    });
    hit.addEventListener("pointerleave", clear);
    svgEl.addEventListener("focus", () => {
      state.activeHoverChart = { key, idx: keyIdx, clientX: null, clientY: null };
      renderAt(keyIdx, null, null);
    });
    svgEl.addEventListener("blur", clear);
    svgEl.addEventListener("keydown", (e) => {
      if (e.key === "ArrowLeft") {
        e.preventDefault();
        renderAt(keyIdx - 1, null, null);
        state.activeHoverChart = { key, idx: keyIdx, clientX: null, clientY: null };
      } else if (e.key === "ArrowRight") {
        e.preventDefault();
        renderAt(keyIdx + 1, null, null);
        state.activeHoverChart = { key, idx: keyIdx, clientX: null, clientY: null };
      } else if (e.key === "Escape") {
        clear();
      }
    });

    if (wasChartFocused) {
      if (state.activeHoverChart && state.activeHoverChart.key === key && state.activeHoverChart.idx != null) {
        keyIdx = Math.max(0, Math.min(n - 1, state.activeHoverChart.idx));
      }
      svgEl.focus({ preventScroll: true });
    } else if (state.activeHoverChart && state.activeHoverChart.key === key) {
      const r = svgEl.getBoundingClientRect();
      const { clientX, clientY, idx } = state.activeHoverChart;
      const inRect = r.width > 0 && r.height > 0 &&
        clientX != null && clientY != null &&
        clientX >= r.left && clientX <= r.right &&
        clientY >= r.top && clientY <= r.bottom;
      if (inRect) {
        renderAt(idx, clientX, clientY);
      } else {
        clear();
      }
    }
  }

  function renderDiskIOChartsAndPartitions() {
    const group = getActiveDiskGroup();
    if (!group) {
      if (els.bpsChartHost) els.bpsChartHost.innerHTML = '<div class="empty-inline">暂无写入数据（需只读挂载主机 /proc）</div>';
      if (els.iopsChartHost) els.iopsChartHost.innerHTML = '<div class="empty-inline">暂无 IOPS 数据</div>';
      if (els.bpsLegendHost) els.bpsLegendHost.innerHTML = "";
      if (els.iopsLegendHost) els.iopsLegendHost.innerHTML = "";
      if (els.bpsTableWrap) els.bpsTableWrap.innerHTML = "";
      if (els.iopsTableWrap) els.iopsTableWrap.innerHTML = "";
      if (els.bpsWindowBadge) els.bpsWindowBadge.textContent = "等待数据";
      if (els.iopsWindowBadge) els.iopsWindowBadge.textContent = "等待数据";
    } else {
      const d = group.disk;
      const allItems = [d].concat(group.parts);

      const bpsSeries = allItems.map((item, idx) => ({
        name: item.label || item.device,
        color: CAT_VARS[idx % CAT_VARS.length],
        isPrimary: idx === 0,
        points: (item.series || []).map((p) => ({ t: p.t, val: Number(p.bps) || 0 })),
      }));

      const iopsSeries = allItems.map((item, idx) => ({
        name: item.label || item.device,
        color: CAT_VARS[idx % CAT_VARS.length],
        isPrimary: idx === 0,
        points: (item.series || []).map((p) => ({ t: p.t, val: Number(p.iops) || 0 })),
      }));

      renderTimeSeriesCard({
        key: "bps",
        compact: true,
        chartHost: els.bpsChartHost,
        legendHost: els.bpsLegendHost,
        tableWrap: els.bpsTableWrap,
        series: bpsSeries,
        unitType: "bps",
        windowBadge: els.bpsWindowBadge,
        ariaLabel: d.device + " 写入速率多系列曲线",
      });

      renderTimeSeriesCard({
        key: "iops",
        compact: true,
        chartHost: els.iopsChartHost,
        legendHost: els.iopsLegendHost,
        tableWrap: els.iopsTableWrap,
        series: iopsSeries,
        unitType: "iops",
        windowBadge: els.iopsWindowBadge,
        ariaLabel: d.device + " 写入 IOPS 多系列曲线",
      });
    }

    // 分区横向对比条（24h 写入量 / 当前速率 / 历史累计 ext4 超级块）
    if (els.partCompareHost) {
      const activeDev = getActiveDevice();
      const ext4Parts = (activeDev && activeDev.ext4_partitions) || [];
      const mode = state.partCompareMode || "24h";
      if (mode === "ext4") {
        if (!ext4Parts.length) {
          if (els.partTopHint) els.partTopHint.textContent = "该系统盘未检测到 ext4 分区或内核未暴露 /sys/fs/ext4";
          els.partCompareHost.innerHTML = '<div class="empty-inline">当前系统盘暂无 ext4 历史累计写入数据，可切换「24h 写入」查看实时分区统计</div>';
        } else {
          const totalBytes = ext4Parts.reduce((a, b) => a + (Number(b.lifetime_bytes) || 0), 0);
          const maxBytes = Math.max(1, ...ext4Parts.map((p) => Number(p.lifetime_bytes) || 0));
          const top = ext4Parts[0];
          const topMp = top.mount_point || top.device;
          const agePart = activeDev && activeDev.ext4_age_days >= 1
            ? '<span title="取自主力 ext4 分区超级块 s_mkfs_time（分区格式化或出厂系统镜像构建时间，可能早于设备购买/激活日期）">分区建盘约 <strong>' + Math.round(activeDev.ext4_age_days) + " 天</strong></span>累计写入 <strong>" + escapeHtml(fmtBytesTotal(totalBytes)) + "</strong>" +
              (activeDev.ext4_daily_avg_bytes > 0 ? "（折算日均 " + escapeHtml(fmtBytesPerDay(activeDev.ext4_daily_avg_bytes)) + "）" : "")
            : "ext4 跨重启累计写入 <strong>" + escapeHtml(fmtBytesTotal(totalBytes)) + "</strong>";
          if (els.partTopHint) {
            els.partTopHint.innerHTML = agePart + " · 主力 <strong>" + escapeHtml(topMp) + "</strong> 占 <strong>" + Number(top.share_percent || 0).toFixed(1) + "%</strong>";
          }
          els.partCompareHost.innerHTML = ext4Parts.map((ep) => {
            const val = Number(ep.lifetime_bytes) || 0;
            const pct = val > 0 ? Math.max(2, (val / maxBytes) * 100) : 0;
            const share = Number(ep.share_percent) || (totalBytes > 0 ? (val * 100 / totalBytes) : 0);
            const cls = share >= 60 && val > 0 ? "warn" : "";
            const shortDev = String(ep.device || "").replace(/（演示数据）$/, "");
            const primaryLabel = ep.mount_point || shortDev;
            const subChip = ep.mount_point ? '<span class="part-dev-chip">' + escapeHtml(shortDev) + "</span>" : "";
            const shareTxt = val > 0 ? '<span class="part-share-txt">' + share.toFixed(1) + "%</span>" : "";
            return (
              '<div class="part-bar-card">' +
                '<div class="part-bar-head">' +
                  '<div class="part-bar-meta">' +
                    '<span class="part-bar-primary" title="' + escapeHtml(ep.mount_point || ep.device) + '">' + escapeHtml(primaryLabel) + "</span>" +
                    subChip +
                    shareTxt +
                  "</div>" +
                  '<span class="part-bar-val ' + (val <= 0 ? "zero" : cls) + '" title="占系统盘历史累计总写入 ' + share.toFixed(1) + '%">' + escapeHtml(fmtBytesTotal(val)) + "</span>" +
                "</div>" +
                '<span class="part-bar-track"><span class="part-bar-fill ' + cls + '" style="width:' + pct.toFixed(1) + '%"></span></span>' +
              "</div>"
            );
          }).join("");
        }
      } else if (!group) {
        if (els.partTopHint) els.partTopHint.textContent = "等待读取系统盘实时 I/O（/proc/diskstats）" + (ext4Parts.length ? " · 可切「历史累计」查看 ext4 总账" : "");
        els.partCompareHost.innerHTML = '<div class="empty-inline">暂无实时分区对比数据</div>';
      } else {
        const parts = group.parts;
        if (!parts.length) {
          if (els.partTopHint) els.partTopHint.textContent = "未识别到独立分区写入记录";
          els.partCompareHost.innerHTML = '<div class="empty-inline">该设备未发现独立分区记录</div>';
        } else {
          const is24h = mode === "24h";
          const vals = parts.map((p) => (is24h ? Number(p.write_mib_24h) || 0 : Number(p.write_bytes_per_sec) || 0));
          const total = vals.reduce((a, b) => a + b, 0);
          const maxVal = Math.max(0.0001, ...vals);
          const topIdx = vals.indexOf(Math.max(...vals));
          const topPart = parts[topIdx];
          const topShare = total > 0 ? Math.round((vals[topIdx] / total) * 100) : 0;

          if (els.partTopHint) {
            const mp = topPart && topPart.mount_point ? "（挂载 " + escapeHtml(topPart.mount_point) + "）" : "";
            const extHint = ext4Parts.length ? " · 可切「历史累计」看跨重启总账" : "";
            const topShort = topPart ? String(topPart.device || "").replace(/（演示数据）$/, "") : "";
            els.partTopHint.innerHTML = topPart && total > 0
              ? "热点分区 <strong>" + escapeHtml(topShort) + "</strong>" + mp + " 占比 <strong>" + topShare + "%</strong>" + extHint
              : "各分区当前暂无明显持续写入" + extHint;
          }

          els.partCompareHost.innerHTML = parts.map((p, idx) => {
            const val = vals[idx];
            const pct = val > 0 ? Math.max(2, (val / maxVal) * 100) : 0;
            const labelStr = is24h ? fmtMiB(val) : fmtBytesPerSec(val);
            const share = total > 0 ? Math.round((val / total) * 100) : 0;
            const cls = share >= 60 && val > 0 ? "warn" : "";
            const shortDev = String(p.device || "").replace(/（演示数据）$/, "");
            const primaryLabel = p.mount_point || shortDev;
            const subChip = p.mount_point ? '<span class="part-dev-chip">' + escapeHtml(shortDev) + "</span>" : "";
            const shareTxt = val > 0 && total > 0 ? '<span class="part-share-txt">' + share + "%</span>" : "";
            return (
              '<div class="part-bar-card">' +
                '<div class="part-bar-head">' +
                  '<div class="part-bar-meta">' +
                    '<span class="part-bar-primary" title="' + escapeHtml(p.mount_point || p.device) + '">' + escapeHtml(primaryLabel) + "</span>" +
                    subChip +
                    shareTxt +
                  "</div>" +
                  '<span class="part-bar-val ' + (val <= 0 ? "zero" : cls) + '">' + escapeHtml(labelStr) + "</span>" +
                "</div>" +
                '<span class="part-bar-track"><span class="part-bar-fill ' + cls + '" style="width:' + pct.toFixed(1) + '%"></span></span>' +
              "</div>"
            );
          }).join("");
        }
      }
    }
  }

  // ---------- Row 2.5: 长期每日写入柱状图（30/90/180/365 天 + 支持系统盘与物理盘） + 写入排行 Top 10 ----------

  function syncDailyIoDeviceOptions() {
    const sel = els.dailyIoDeviceSelect;
    if (!sel) return;
    const opts = [];
    const seen = new Set();
    (state.devices || []).forEach((d) => {
      const cleanName = d.name.replace(/（演示数据）$/, " (演示)");
      const roleSuffix = d.role ? " (" + d.role + ")" : "";
      opts.push({ value: d.name, label: "系统盘 · " + cleanName + roleSuffix });
      seen.add(d.name);
    });
    ((state.system && state.system.disks) || []).forEach((d) => {
      const short = (d.device || "").replace(/^\/dev\//, "");
      if (short && !seen.has(short)) {
        const shortKind = (d.kind || "硬盘").replace("NVMe SSD", "NVMe").replace("SATA SSD", "SSD");
        opts.push({ value: short, label: shortKind + " · " + short });
        seen.add(short);
      }
    });
    const sig = opts.map((o) => o.value).join("|");
    if (sel.getAttribute("data-sig") !== sig) {
      sel.setAttribute("data-sig", sig);
      sel.innerHTML = opts.map((o) => '<option value="' + escapeHtml(o.value) + '">' + escapeHtml(o.label) + "</option>").join("");
    }
    const desired = state.dailyIoDevice && opts.some((o) => o.value === state.dailyIoDevice)
      ? state.dailyIoDevice
      : (state.currentDevice || (opts[0] && opts[0].value) || "");
    if (desired) {
      state.dailyIoDevice = desired;
      sel.value = desired;
    } else {
      state.dailyIoDevice = "";
    }
  }

  function loadDailyIOOnly() {
    syncDailyIoDeviceOptions();
    const target = state.dailyIoDevice || state.currentDevice;
    if (!target) {
      state.dailyIO = null;
      renderDailyIOChart(null);
      return Promise.resolve();
    }
    const seq = ++state.dailyIoReqSeq;
    const reqDays = state.dailyIoDays;
    return fetch("/api/daily-io?device=" + encodeURIComponent(target) + "&days=" + reqDays, { cache: "no-store" })
      .then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); })
      .then((dailyIo) => {
        if (seq !== state.dailyIoReqSeq) return;
        state.dailyIO = dailyIo;
        renderDailyIOChart(dailyIo);
      })
      .catch(() => {
        if (seq !== state.dailyIoReqSeq) return;
        if (document.body.classList.contains("auth-locked")) return;
        const alreadyShowing = Boolean(state.dailyIO && state.dailyIO.device === target && state.dailyIO.days && state.dailyIO.days.length === reqDays);
        if (!alreadyShowing && els.dailyIoChartHost) {
          els.dailyIoChartHost.innerHTML = '<div class="empty-inline">每日写入数据加载失败，稍后将自动重试</div>';
        }
      });
  }

  function renderDailyIOChart(summary) {
    const host = els.dailyIoChartHost;
    const tableWrap = els.dailyIoTableWrap;
    if (!host) return;

    const reqDays = state.dailyIoDays || 30;
    const rawDays = (summary && summary.days) || [];
    const trackedDays = (summary && summary.tracked_days) || 0;
    const trackedSecs = Number(summary && summary.tracked_seconds) || 0;
    const hasAnyData = trackedDays > 0 || trackedSecs > 0 || rawDays.some((d) => Number(d.written_bytes) > 0 || Number(d.tracked_secs) > 0);
    const avg30 = Number(summary && (summary.avg_daily_bytes_30d || summary.stable_daily_bytes)) || 0;
    const avgGB = avg30 / 1e9;
    const spikeMult = Number(state.settings && state.settings.spike_multiplier) || 2.5;
    const warnGB = Number(state.settings && state.settings.daily_write_warn_gb) || 20;
    const fmtTrackedDur = (secs) => {
      const s = Number(secs) || 0;
      if (s <= 0) return "—";
      if (s < 3600) return Math.max(1, Math.round(s / 60)) + " 分钟";
      return (s / 3600).toFixed(1) + " 小时";
    };
    const isAggregated = reqDays > 35;
    const bucketSize = reqDays <= 35 ? 1 : reqDays <= 190 ? 7 : 14;

    if (els.dailyIoTitle) {
      els.dailyIoTitle.textContent = isAggregated
        ? "近 " + reqDays + " 天写入走势（按" + (bucketSize === 7 ? "周" : "双周") + "日均）"
        : "近 " + reqDays + " 天每日写入量";
    }
    if (els.dailyIoBadge) {
      if (!hasAnyData) {
        els.dailyIoBadge.textContent = "等待落盘";
      } else if (trackedSecs > 0 && trackedSecs < 86400) {
        els.dailyIoBadge.textContent = trackedSecs >= 3600
          ? "已测 " + (trackedSecs / 3600).toFixed(1) + " 小时"
          : "已测 " + Math.max(1, Math.round(trackedSecs / 60)) + " 分钟";
      } else {
        els.dailyIoBadge.textContent = "累计已测 " + Math.max(1, trackedDays) + " 天";
      }
    }
    if (els.dailyIoAvgPill) {
      els.dailyIoAvgPill.textContent = avg30 > 0
        ? (trackedDays < 1 ? "折算日均 " : "日均 ") + fmtBytesPerDay(avg30)
        : "日均 —";
    }

    if (!rawDays.length || !hasAnyData) {
      host.innerHTML = '<div class="empty-inline">正在积累该磁盘的每日写入记录，持续运行后自动绘制长期柱状图</div>';
      if (tableWrap) tableWrap.innerHTML = "";
      return;
    }

    // 30天逐日绘制；90/180/365天按周/双周合并成粗细舒适的聚合柱，避免柱子挤成细线
    const buckets = [];
    for (let i = 0; i < rawDays.length; i += bucketSize) {
      const slice = rawDays.slice(i, i + bucketSize);
      let sumBytes = 0;
      let sumSecs = 0;
      let activeDays = 0;
      let peakDayGB = 0;
      slice.forEach((d) => {
        const b = Number(d.written_bytes) || 0;
        const sec = Number(d.tracked_secs) || 0;
        sumBytes += b;
        sumSecs += sec;
        if (sec > 0 || b > 0) {
          activeDays++;
          if (b / 1e9 > peakDayGB) peakDayGB = b / 1e9;
        }
      });
      const avgDayGB = activeDays > 0 ? (sumBytes / activeDays) / 1e9 : 0;
      buckets.push({
        startDate: slice[0].date,
        endDate: slice[slice.length - 1].date,
        label: slice[0].date.slice(5),
        valueGB: avgDayGB,
        totalBytes: sumBytes,
        totalSecs: sumSecs,
        activeDays,
        peakDayGB,
        hasData: activeDays > 0,
      });
    }

    const vals = buckets.map((b) => b.valueGB);
    const maxBarVal = Math.max(0, ...vals);
    const hasMultiDay = trackedDays >= 2;
    const maxVal = hasMultiDay
      ? Math.max(0.1, maxBarVal, avgGB * 1.25)
      : Math.max(0.01, maxBarVal * 1.25);
    const yMax = niceMax(maxVal);

    const W = 680;
    const H = 196;
    const padL = 54;
    const padR = 44;
    const padT = 18;
    const padB = 26;
    const plotW = W - padL - padR;
    const plotH = H - padT - padB;

    let gridSvg = "";
    [0, 0.25, 0.5, 0.75, 1].forEach((r, idx) => {
      const v = yMax * r;
      const y = padT + plotH * (1 - r);
      gridSvg += '<line class="' + (idx === 0 ? "chart-axis-line" : "chart-gridline") + '" x1="' + padL + '" y1="' + y.toFixed(1) + '" x2="' + (W - padR) + '" y2="' + y.toFixed(1) + '"/>';
      let tickStr = "0";
      if (v > 0) {
        if (v < 1) tickStr = Math.round(v * 1000) + " MB";
        else tickStr = (v >= 10 ? v.toFixed(0) : v.toFixed(1)) + " GB";
      }
      gridSvg += '<text class="chart-tick" x="' + (padL - 8) + '" y="' + (y + 3.5).toFixed(1) + '" text-anchor="end">' + escapeHtml(tickStr) + "</text>";
    });

    if (hasMultiDay && avgGB > 0) {
      const avgY = padT + plotH * (1 - Math.min(1, avgGB / yMax));
      gridSvg += '<line class="chart-ref-line" x1="' + padL + '" y1="' + avgY.toFixed(1) + '" x2="' + (W - padR) + '" y2="' + avgY.toFixed(1) + '" stroke="var(--pri)"/>';
      gridSvg += '<text class="chart-ref-label" x="' + (W - padR + 5) + '" y="' + (avgY + 3.5).toFixed(1) + '" text-anchor="start" fill="var(--pri)">均值</text>';
    }

    const slotW = plotW / buckets.length;
    const barW = Math.max(6, Math.min(20, slotW - 4));
    const targetDevName = (summary && summary.device) || state.dailyIoDevice || "";
    const matchedSysDev = (state.devices || []).find((d) => d.name === targetDevName);
    const isEMMC = Boolean(
      /^mmcblk/i.test(targetDevName) ||
      (matchedSysDev && (!matchedSysDev.kind || matchedSysDev.kind === "emmc" || matchedSysDev.kind === "emmc_nvme_bridge" || matchedSysDev.kind === "emmc_sata_bridge"))
    );
    let barsSvg = "";
    let spikeCount = 0;
    const peakCandidates = [];

    buckets.forEach((b, idx) => {
      const gb = b.valueGB;
      const cx = padL + slotW * (idx + 0.5);
      const bx = cx - barW / 2;
      const checkPeak = isAggregated ? b.peakDayGB : gb;
      // eMMC 20GB/天固定预警仅用于系统盘 eMMC；NVMe/HDD 等物理盘日写本就常高于 20GB，严格按相对均值倍数判定异常尖峰
      const isSpike = b.hasData && (
        (avgGB > 0 && checkPeak >= avgGB * spikeMult) ||
        (isEMMC && checkPeak >= warnGB)
      );
      if (isSpike) spikeCount++;

      if (b.hasData) {
        const bh = Math.max(4, (Math.min(gb, yMax) / yMax) * plotH);
        const by = padT + plotH - bh;
        const rad = Math.min(4, barW / 2, bh / 2);
        const fill = isSpike ? "var(--cat-2)" : "var(--pri)";
        const path =
          "M " + bx.toFixed(1) + " " + (padT + plotH).toFixed(1) +
          " L " + bx.toFixed(1) + " " + (by + rad).toFixed(1) +
          " Q " + bx.toFixed(1) + " " + by.toFixed(1) + " " + (bx + rad).toFixed(1) + " " + by.toFixed(1) +
          " L " + (bx + barW - rad).toFixed(1) + " " + by.toFixed(1) +
          " Q " + (bx + barW).toFixed(1) + " " + by.toFixed(1) + " " + (bx + barW).toFixed(1) + " " + (by + rad).toFixed(1) +
          " L " + (bx + barW).toFixed(1) + " " + (padT + plotH).toFixed(1) + " Z";
        const totPBar = fmtBytesParts(b.totalBytes);
        const ariaDesc = isAggregated
          ? (b.startDate + " 日均 " + gb.toFixed(2) + " GB")
          : (b.startDate + " 当日累计 " + (gb >= 0.01 ? gb.toFixed(2) + " GB" : totPBar.num + " " + totPBar.unit));
        barsSvg += '<path class="daily-io-bar" d="' + path + '" fill="' + fill + '" data-dio-idx="' + idx + '" tabindex="0" aria-label="' + escapeHtml(ariaDesc) + '"></path>';
        if (isSpike && !isAggregated) {
          peakCandidates.push({ cx, by, gb });
        }
      } else {
        barsSvg += '<line x1="' + bx.toFixed(1) + '" y1="' + (padT + plotH - 1) + '" x2="' + (bx + barW).toFixed(1) + '" y2="' + (padT + plotH - 1) + '" stroke="var(--axis)" stroke-width="1.5" stroke-dasharray="2 2"></line>';
        barsSvg += '<rect x="' + (cx - slotW / 2).toFixed(1) + '" y="' + padT + '" width="' + slotW.toFixed(1) + '" height="' + plotH + '" fill="transparent" data-dio-idx="' + idx + '" tabindex="0" aria-label="' + escapeHtml(b.startDate + " 无记录") + '"></rect>';
      }

      const tickEvery = Math.max(1, Math.ceil(buckets.length / 5));
      const tooCloseToEnd = idx !== buckets.length - 1 && (buckets.length - 1 - idx) < Math.max(2, Math.ceil(tickEvery * 0.6));
      if (idx === 0 || idx === buckets.length - 1 || (idx % tickEvery === 0 && !tooCloseToEnd)) {
        const anchor = idx === 0 ? "start" : idx === buckets.length - 1 ? "end" : "middle";
        barsSvg += '<text class="chart-tick" x="' + cx.toFixed(1) + '" y="' + (H - 6) + '" text-anchor="' + anchor + '">' + escapeHtml(b.label) + "</text>";
      }
    });

    // 柱顶峰值标注防拥挤：按写入量从大到小优先标注，最多 4 个且彼此水平间距 >= 44px
    if (peakCandidates.length > 0) {
      peakCandidates.sort((a, b) => b.gb - a.gb);
      const placed = [];
      for (let i = 0; i < peakCandidates.length && placed.length < 4; i++) {
        const c = peakCandidates[i];
        if (placed.some((p) => Math.abs(p.cx - c.cx) < 44)) continue;
        placed.push(c);
        const label = (c.gb >= 100 ? c.gb.toFixed(0) : c.gb.toFixed(1)) + "G";
        barsSvg += '<text class="chart-ref-label" x="' + c.cx.toFixed(1) + '" y="' + Math.max(11, c.by - 4).toFixed(1) + '" text-anchor="middle" fill="var(--warn)">' + label + "</text>";
      }
    }

    const focusedDio = captureFocusKey(host, "data-dio-idx");
    dismissTooltipIfIn(host);
    host.innerHTML = '<svg class="svg-chart" viewBox="0 0 ' + W + " " + H + '" role="group" aria-label="长期每日写入量柱状图">' + gridSvg + barsSvg + "</svg>";

    if (els.dailyIoFoot) {
      const retDays = (state.settings && state.settings.retention_days) || 180;
      const spikeFiltered = Math.max(0, Number(summary && summary.spike_filtered_days) || 0);
      const spikeRule = isEMMC
        ? "≥ 均值 " + spikeMult + "× 或 ≥ " + warnGB + " GB/天"
        : "≥ 均值 " + spikeMult + "×";
      els.dailyIoFoot.textContent = (spikeCount > 0
        ? "所选周期内发现 " + spikeCount + (isAggregated ? " 个时段含" : " 天") + "异常高写日（橙色柱，" + spikeRule + "）。"
        : "所选周期内写入走势平稳，未触及高写高亮线（" + spikeRule + "）。") +
        (spikeFiltered > 0 ? "计算长期均值时已自动平滑 " + spikeFiltered + " 天突发高写尖峰。" : "") +
        "当前数据保留上限 " + retDays + " 天（可在「设置」调整）。";
    }

    host.querySelectorAll("[data-dio-idx]").forEach((el) => {
      const idx = Number(el.getAttribute("data-dio-idx"));
      const b = buckets[idx];
      if (!b) return;
      const totP = fmtBytesParts(b.totalBytes);
      const head = b.startDate === b.endDate ? b.startDate : b.startDate + " ~ " + b.endDate;
      const multStr = trackedDays >= 1 && avgGB > 0 && b.valueGB > 0 ? (b.valueGB / avgGB).toFixed(1) + "× 均值" : "—";
      const html = isAggregated
        ? '<div class="tt-head">' + escapeHtml(head) + "</div>" +
          '<div class="tt-row"><span class="tt-key">周期日均写入</span><span class="tt-val">' + escapeHtml(b.valueGB.toFixed(2) + " GB/天") + "</span></div>" +
          '<div class="tt-row"><span class="tt-key">周期累计总量</span><span class="tt-val">' + escapeHtml(totP.num + " " + totP.unit) + "</span></div>" +
          '<div class="tt-row"><span class="tt-key">期间单日最高</span><span class="tt-val">' + escapeHtml(b.peakDayGB.toFixed(2) + " GB") + "</span></div>" +
          '<div class="tt-row"><span class="tt-key">有效记录天数</span><span class="tt-val">' + b.activeDays + " 天</span></div>"
        : '<div class="tt-head">' + escapeHtml(head) + "</div>" +
          '<div class="tt-row"><span class="tt-key">当日累计写入</span><span class="tt-val">' + escapeHtml(b.valueGB >= 0.01 ? b.valueGB.toFixed(2) + " GB" : totP.num + " " + totP.unit) + "</span></div>" +
          (trackedDays >= 1 ? '<div class="tt-row"><span class="tt-key">相对长期均值</span><span class="tt-val">' + escapeHtml(multStr) + "</span></div>" : "") +
          '<div class="tt-row"><span class="tt-key">当日监测时长</span><span class="tt-val">' + escapeHtml(fmtTrackedDur(b.totalSecs)) + "</span></div>";
      el.addEventListener("pointerenter", (e) => showTooltip(e.clientX, e.clientY, html, host));
      el.addEventListener("pointermove", (e) => showTooltip(e.clientX, e.clientY, html, host));
      el.addEventListener("pointerleave", hideTooltip);
      el.addEventListener("focus", () => showTooltipForEl(el, html, host));
      el.addEventListener("blur", hideTooltip);
    });
    restoreFocusKey(host, focusedDio);

    if (tableWrap) {
      const recentRows = rawDays.filter((d) => (Number(d.tracked_secs) || 0) > 0 || (Number(d.written_bytes) || 0) > 0).slice().reverse().slice(0, 20);
      tableWrap.innerHTML =
        '<table class="data-table"><thead><tr><th>日期</th><th>当日写入</th><th>监测时长</th><th>平均速度</th></tr></thead><tbody>' +
        recentRows.map((d) => {
          const p = fmtBytesParts(d.written_bytes);
          return "<tr><td>" + escapeHtml(d.date) + "</td><td>" + escapeHtml(p.num + " " + p.unit) + "</td><td>" + escapeHtml(fmtTrackedDur(d.tracked_secs)) + "</td><td>" + escapeHtml(fmtBytesPerSec(d.avg_bps || 0)) + "</td></tr>";
        }).join("") +
        "</tbody></table>";
    }
  }

  function parentBlockBase(dev) {
    const clean = String(dev || "").replace(/^.*\//, "").replace(/（.*$/, "").trim();
    const m1 = clean.match(/^((?:mmcblk|nvme\d+n)\d+)p\d+$/);
    if (m1) return m1[1];
    const m2 = clean.match(/^((?:sd|vd|hd|xvd)[a-z]{1,2})\d+$/);
    if (m2) return m2[1];
    return clean;
  }

  function normalizeAllMounts(mounts, allMounts) {
    if (allMounts && typeof allMounts === "object" && Object.keys(allMounts).length > 0) {
      return allMounts;
    }
    if (!mounts || typeof mounts !== "object") return null;
    const out = {};
    Object.keys(mounts).forEach((dev) => {
      const mp = mounts[dev];
      if (mp) out[dev] = [String(mp)];
    });
    return out;
  }

  function inferSysMountBases(allMounts) {
    const bases = {};
    if (!allMounts || typeof allMounts !== "object") return bases;
    const core = { "/": true, "/boot": true, "/boot/efi": true, "/overlay": true, "/zspace": true, "/zspace/applications/logs": true, "/logs": true };
    Object.keys(allMounts).forEach((dev) => {
      const mps = Array.isArray(allMounts[dev]) ? allMounts[dev] : [allMounts[dev]];
      const base = parentBlockBase(dev);
      if (!base) return;
      if (base.startsWith("mmcblk")) {
        bases[base] = true;
        return;
      }
      for (let i = 0; i < mps.length; i++) {
        if (core[String(mps[i] || "")]) {
          bases[base] = true;
          break;
        }
      }
    });
    return bases;
  }

  function classifyWriterFilePath(fp, sysDiskTerm, allMounts) {
    const p = String(fp || "").trim();
    if (!p) return null;
    const sysName = sysDiskTerm || "系统盘/eMMC";
    if (allMounts && typeof allMounts === "object") {
      const sysBases = inferSysMountBases(allMounts);
      if (Object.keys(sysBases).length > 0) {
        let bestDev = "";
        let bestLen = 0;
        Object.keys(allMounts).forEach((dev) => {
          const mps = Array.isArray(allMounts[dev]) ? allMounts[dev] : [allMounts[dev]];
          mps.forEach((rawMp) => {
            const mp = String(rawMp || "").replace(/\/+$/, "");
            if (!mp) return;
            if ((p === mp || p.startsWith(mp + "/")) && mp.length > bestLen) {
              bestLen = mp.length;
              bestDev = dev;
            }
          });
        });
        if (bestDev) {
          if (sysBases[parentBlockBase(bestDev)]) {
            return { cls: "sys", label: "系统盘", tip: "写入系统目录（" + bestDev + "），会直接消耗" + sysName + "寿命" };
          }
          return { cls: "pool", label: "用户盘", tip: "写入用户存储池/数据盘（" + bestDev + "），不直接磨损" + sysName };
        }
      }
    }
    if (/^\/(data_[a-z]\d*|data\/udata|tmp\/zfsv\d|vol\d+|volume\d+|mnt\/|share\/|zpool|pool|storage)/i.test(p)) {
      return { cls: "pool", label: "用户盘", tip: "写入用户存储池/数据盘，不直接磨损" + sysName };
    }
    if (/^\/(zspace|overlay|logs(\/|$)|var\/log|var\/lib\/docker|var\/lib\/containerd|var\/cache|var\/tmp|etc\/|boot\/|root\/|usr\/|tmp\/transcode)/i.test(p)) {
      return { cls: "sys", label: "系统盘", tip: "写入系统目录，会直接消耗" + sysName + "寿命" };
    }
    return null;
  }

  function resolveWriterTarget(w, mounts) {
    if (!w) return "other";
    const t = String(w.target || "").toLowerCase();
    if (t === "sysdisk" || t === "datadisk" || t === "mixed") return t;
    let hasSys = false;
    let hasData = false;
    (w.active_files || []).forEach((fp) => {
      const tag = classifyWriterFilePath(fp, "", mounts);
      if (tag && tag.cls === "sys") hasSys = true;
      if (tag && tag.cls === "pool") hasData = true;
    });
    if (hasSys && hasData) return "mixed";
    if (hasSys) return "sysdisk";
    if (hasData) return "datadisk";
    return "other";
  }

  function setWritersTarget(target) {
    const next = target === "datadisk" || target === "all" ? target : "sysdisk";
    state.writersTarget = next;
    document.querySelectorAll("[data-writers-target]").forEach((b) => {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-writers-target") === next));
    });
    if (state.writers) renderWriters(state.writers);
  }

  function renderWriters(snap) {
    const host = els.writersListHost;
    if (!host) return;
    const prevWritersFocus = captureFocusKey(host, "data-jump-writers-target");
    const period = (snap && snap.period) || state.writersPeriod || "live";
    const target = state.writersTarget || "sysdisk";
    if (!snap || !snap.available) {
      const disabledBySetting = Boolean(state.settings && state.settings.enable_process_io === false);
      if (els.writersBadge) els.writersBadge.textContent = disabledBySetting ? "已关闭" : "需特权";
      if (els.writersCntSys) els.writersCntSys.textContent = "0";
      if (els.writersCntData) els.writersCntData.textContent = "0";
      if (els.writersCntAll) els.writersCntAll.textContent = "0";
      if (els.writersSubHint) els.writersSubHint.textContent = disabledBySetting ? "设置中已关闭" : "只读降级";
      state.writersLastHtml = "";
      state.writersLastStructKey = "";
      host.innerHTML = '<div class="empty-inline">' + escapeHtml((snap && snap.note) || "开启 privileged: true 与 pid: host 后可追踪宿主机写入进程与活跃文件") + "</div>";
      return;
    }

    const activeDev = getActiveDevice();
    const isGenericSysDev = Boolean(activeDev && (activeDev.kind === "nvme_sys" || activeDev.kind === "sata_sys"));
    const sysDiskTerm = isGenericSysDev ? "系统盘" : "系统盘/eMMC";
    if (els.writersTargetSysLabel) {
      els.writersTargetSysLabel.textContent = isGenericSysDev ? "系统盘" : "系统盘 (eMMC)";
    }

    const allList = snap.writers || [];
    const mounts = normalizeAllMounts(snap.mounts, snap.all_mounts);
    const sysList = allList.filter((w) => {
      const t = resolveWriterTarget(w, mounts);
      return t === "sysdisk" || t === "mixed";
    });
    const dataList = allList.filter((w) => {
      const t = resolveWriterTarget(w, mounts);
      return t === "datadisk" || t === "mixed";
    });

    if (els.writersCntSys) els.writersCntSys.textContent = String(sysList.length);
    if (els.writersCntData) els.writersCntData.textContent = String(dataList.length);
    if (els.writersCntAll) els.writersCntAll.textContent = String(allList.length);

    const matchedList = target === "sysdisk" ? sysList : target === "datadisk" ? dataList : allList;
    const list = matchedList.slice(0, 10);
    if (els.writersBadge) {
      els.writersBadge.textContent = !list.length
        ? "暂无"
        : (matchedList.length > list.length ? "Top " + list.length + " / " + matchedList.length : "Top " + list.length);
    }

    if (els.writersSubHint) {
      const periodTag = period === "live" ? "实时速率" : (snap.period_label || "周期累计");
      if (target === "sysdisk") {
        els.writersSubHint.textContent = periodTag + " · 仅显示落盘至" + sysDiskTerm + "的进程（单进程总写入量由内核统一统计）";
      } else if (target === "datadisk") {
        els.writersSubHint.textContent = periodTag + " · 仅显示落盘至用户硬盘/存储池与虚拟机的进程（不直接磨损" + sysDiskTerm + "）";
      } else {
        els.writersSubHint.textContent = periodTag + " · 展示整机全部硬盘写入进程，重点排查 [系统盘] 标签";
      }
    }

    const viewKey = period + "|" + target;
    if (!list.length) {
      if (target === "sysdisk" && dataList.length > 0) {
        host.innerHTML =
          '<div class="empty-inline writers-empty-box">' +
            '<span>当前周期暂无活跃的' + sysDiskTerm + '写入进程</span>' +
            '<button class="inline-switch-btn" type="button" data-jump-writers-target="datadisk">查看用户硬盘 (' + dataList.length + ")</button>" +
          "</div>";
      } else if (target === "datadisk" && sysList.length > 0) {
        host.innerHTML =
          '<div class="empty-inline writers-empty-box">' +
            '<span>当前周期暂无活跃的用户硬盘写入进程</span>' +
            '<button class="inline-switch-btn" type="button" data-jump-writers-target="sysdisk">查看系统盘 (' + sysList.length + ")</button>" +
          "</div>";
      } else if (target !== "all" && allList.length > 0) {
        host.innerHTML =
          '<div class="empty-inline writers-empty-box">' +
            '<span>当前分类暂无匹配进程（部分进程尚未识别目标路径）</span>' +
            '<button class="inline-switch-btn" type="button" data-jump-writers-target="all">查看全部 (' + allList.length + ")</button>" +
          "</div>";
      } else {
        host.innerHTML = '<div class="empty-inline">' + escapeHtml(snap.note || "当前周期暂无进程写入记录，持续运行后自动汇总") + "</div>";
      }
      state.writersLastHtml = "";
      state.writersLastStructKey = "";
      state.writersLastViewKey = viewKey;
      restoreFocusKey(host, prevWritersFocus);
      return;
    }

    const prepared = list.map((w, idx) => {
      const wTarget = resolveWriterTarget(w, mounts);
      const catCls = w.category === "docker" ? "docker" : w.category === "system" ? "system" : "";
      const catLabel = w.container || (w.category === "docker" ? "容器" : w.category === "system" ? "系统服务" : "进程");
      const totParts = fmtBytesParts(w.total_write_bytes);
      const liveBps = Number(w.write_bytes_per_sec) || 0;
      const isHot = period === "live"
        ? liveBps >= 50 * 1024
        : (idx === 0 && (Number(w.period_write_bytes) || 0) >= 1e9);

      let mainVal = "";
      let subVal = "";
      if (period === "live") {
        mainVal = fmtBytesPerSec(liveBps);
        subVal = "累计 " + totParts.num + " " + totParts.unit;
      } else {
        const pBytes = Number(w.period_write_bytes) || Number(w.total_write_bytes) || 0;
        const pParts = fmtBytesParts(pBytes);
        mainVal = pParts.num + " " + pParts.unit;
        if (liveBps >= 1) {
          subVal = "实时 " + fmtBytesPerSec(liveBps);
        } else if (period !== "total" && (Number(w.total_write_bytes) || 0) > pBytes) {
          subVal = "总计 " + totParts.num + " " + totParts.unit;
        } else {
          subVal = "当前空闲";
        }
      }

      const activeFiles = (w.active_files || []).slice();
      if ((target === "sysdisk" || target === "datadisk") && activeFiles.length > 1) {
        const wantCls = target === "sysdisk" ? "sys" : "pool";
        activeFiles.sort((a, b) => {
          const ta = classifyWriterFilePath(a, sysDiskTerm, mounts);
          const tb = classifyWriterFilePath(b, sysDiskTerm, mounts);
          return (tb && tb.cls === wantCls ? 1 : 0) - (ta && ta.cls === wantCls ? 1 : 0);
        });
      }
      const shownFiles = activeFiles.slice(0, 6);
      return { w, idx, wTarget, catCls, catLabel, isHot, mainVal, subVal, shownFiles };
    });

    // 非实时周期下，若条目顺序、累计主值与活跃文件均未变化，仅原地刷新副标签速率文字，避免 DOM 重建打断悬停提示与选中状态
    const structKey = viewKey + "|" + matchedList.length + "|" + prepared.map((p) =>
      p.w.name + "\t" + (p.w.container || "") + "\t" + p.wTarget + "\t" + p.mainVal + "\t" + p.shownFiles.join(",")
    ).join("\n");
    if (period !== "live" && state.writersLastViewKey === viewKey && state.writersLastStructKey === structKey) {
      const subEls = host.querySelectorAll("[data-writer-sub]");
      if (subEls.length === prepared.length) {
        prepared.forEach((p, i) => {
          if (subEls[i].textContent !== p.subVal) subEls[i].textContent = p.subVal;
        });
        return;
      }
    }

    const truncFootHtml = matchedList.length > list.length
      ? '<div class="writers-trunc-foot">已展示按写入量排序的前 ' + list.length + " 项，当前分类共追踪 " + matchedList.length + " 项</div>"
      : "";
    const nextHtml = prepared.map((p) => {
      const { w, idx, wTarget, catCls, catLabel, isHot, mainVal, subVal, shownFiles } = p;
      let targetPillHtml = "";
      if (wTarget === "mixed") {
        targetPillHtml = '<span class="writer-target-pill mixed" title="该进程同时打开了系统盘与用户硬盘写入文件；Linux 内核按进程统一统计总写入，右侧数值为双盘合计，并非全部消耗系统盘">同时写双盘</span>';
      } else if (target === "all") {
        if (wTarget === "sysdisk") {
          targetPillHtml = '<span class="writer-target-pill sys" title="落盘至系统盘/eMMC">系统盘</span>';
        } else if (wTarget === "datadisk") {
          targetPillHtml = '<span class="writer-target-pill pool" title="落盘至用户硬盘/存储池">用户盘</span>';
        }
      }
      const fmtDispPath = (fp) => String(fp || "").replace(/[0-9a-f]{64}/gi, (m) => m.slice(0, 12) + "…");
      const isContainerProc = /^(?:容器|LXC )/i.test(String(w.container || "").trim());
      let filesHtml = "";
      if (shownFiles.length) {
        if (target === "sysdisk" || target === "datadisk") {
          const otherCls = target === "sysdisk" ? "pool" : "sys";
          const primaryFiles = [];
          const otherFiles = [];
          shownFiles.forEach((fp) => {
            // 容器进程在非 mixed 状态下已由内核 mnt_id 确认落盘目标，不用宿主机路径正则把容器内路径（如 /var/log/...）错标成「另写系统盘」
            const tag = (isContainerProc && wTarget !== "mixed")
              ? null
              : classifyWriterFilePath(fp, sysDiskTerm, mounts);
            if (tag && tag.cls === otherCls) otherFiles.push({ fp, tag });
            else primaryFiles.push({ fp, tag });
          });
          const primaryRows = primaryFiles.slice(0, 3).map(({ fp, tag }) => {
            const tagHtml = tag ? '<span class="writer-path-tag ' + tag.cls + '" title="' + escapeHtml(tag.tip) + '">' + escapeHtml(tag.label) + "</span>" : "";
            return '<div class="writer-file-row">' + tagHtml + '<span class="writer-file-path" title="' + escapeHtml(fp) + '">↳ ' + escapeHtml(fmtDispPath(fp)) + "</span></div>";
          }).join("");
          let otherRow = "";
          if (otherFiles.length) {
            const firstPath = fmtDispPath(otherFiles[0].fp);
            const moreTxt = otherFiles.length > 1 ? " 等 " + otherFiles.length + " 项" : "";
            const fullList = otherFiles.map((x) => x.fp).join("\n");
            const noteText = target === "sysdisk"
              ? "另写用户盘（不耗" + sysDiskTerm + "，右上为双盘合计）：" + firstPath + moreTxt
              : "另写" + sysDiskTerm + "（右上为双盘合计）：" + firstPath + moreTxt;
            otherRow = '<div class="writer-mixed-note" title="' + escapeHtml("同时写入另一块盘的路径（内核按单进程统一统计总字节）：\n" + fullList) + '">' + escapeHtml(noteText) + "</div>";
          }
          filesHtml = '<div class="writer-files">' + primaryRows + otherRow + "</div>";
        } else {
          filesHtml = '<div class="writer-files">' + shownFiles.slice(0, 3).map((fp) => {
            const tag = (isContainerProc && wTarget !== "mixed")
              ? null
              : classifyWriterFilePath(fp, sysDiskTerm, mounts);
            const tagHtml = tag ? '<span class="writer-path-tag ' + tag.cls + '" title="' + escapeHtml(tag.tip) + '">' + escapeHtml(tag.label) + "</span>" : "";
            return '<div class="writer-file-row">' + tagHtml + '<span class="writer-file-path" title="' + escapeHtml(fp) + '">↳ ' + escapeHtml(fmtDispPath(fp)) + "</span></div>";
          }).join("") + "</div>";
        }
      }
      return (
        '<div class="writer-item">' +
          '<div class="writer-top">' +
            '<div class="writer-id">' +
              '<span class="writer-rank ' + (idx < 3 ? "top" : "") + '">' + (idx + 1) + "</span>" +
              '<span class="writer-name" title="' + escapeHtml(w.command || w.name) + '">' + escapeHtml(w.name) + "</span>" +
              '<span class="writer-cat ' + catCls + '">' + escapeHtml(catLabel) + "</span>" +
              targetPillHtml +
            "</div>" +
            '<div class="writer-rate-wrap">' +
              '<span class="writer-rate ' + (isHot ? "hot" : "") + '">' + escapeHtml(mainVal) + "</span>" +
              '<span class="writer-total" data-writer-sub="' + idx + '">' + escapeHtml(subVal) + "</span>" +
            "</div>" +
          "</div>" +
          filesHtml +
        "</div>"
      );
    }).join("") + truncFootHtml;

    const sameView = state.writersLastViewKey === viewKey;
    if (!sameView || state.writersLastHtml !== nextHtml) {
      const prevScrollTop = sameView ? host.scrollTop : 0;
      host.innerHTML = nextHtml;
      host.scrollTop = prevScrollTop;
      state.writersLastHtml = nextHtml;
      state.writersLastViewKey = viewKey;
      state.writersLastStructKey = structKey;
    }
  }

  // ---------- Row 3 Left: JEDEC Type A / B 磨损趋势线（/api/history） ----------

  function renderWearHistoryChart(samples) {
    const dev = getActiveDevice();
    const devName = state.currentDevice || "";
    const isSmart = isSmartSystemDevice(dev);

      const hideExt4Wear = isExt4EstDevice(dev) && !isLifespanEstimateEnabled();
      if (els.wearChartTitle) {
        els.wearChartTitle.textContent = isExt4EstDevice(dev)
          ? (hideExt4Wear ? "系统盘 ext4 写入记录追踪" : "系统盘估算磨损趋势（ext4 · 基准 " + state.enduranceFactor + "×）")
          : (isSmart ? "系统盘磨损百分比趋势（%）" : "JEDEC Type A / B 磨损档位趋势");
      }

    if (hideExt4Wear) {
      if (els.wearChartHost) {
        els.wearChartHost.innerHTML = '<div class="empty-inline">当前未开启寿命年限估算，已隐去基于主观耐写倍数的估算磨损曲线；请结合上方「近 30 天每日写入量」与「历史累计」分区明细查看客观实测数据。</div>';
      }
      if (els.wearLegendHost) els.wearLegendHost.innerHTML = "";
      if (els.wearTableWrap) els.wearTableWrap.innerHTML = "";
      if (els.wearWindowBadge) els.wearWindowBadge.textContent = "客观追踪";
      return;
    }

    if (!samples || samples.length < 2) {
      if (els.wearChartHost) {
        els.wearChartHost.innerHTML = isSmart
          ? '<div class="empty-inline">历史样本不足 2 条，持续运行后将自动绘制已用寿命（%）趋势曲线</div>'
          : '<div class="empty-inline">历史样本不足 2 条，持续运行后将自动绘制 Type A / B 磨损曲线</div>';
      }
      if (els.wearLegendHost) els.wearLegendHost.innerHTML = "";
      if (els.wearTableWrap) els.wearTableWrap.innerHTML = "";
      if (els.wearWindowBadge) els.wearWindowBadge.textContent = "等待数据";
      return;
    }

    if (isSmart) {
      const smartPts = samples
        .filter((s) => s.used_percent != null && Number(s.used_percent) >= 0)
        .map((s) => ({ t: s.time, val: Math.max(0, Math.min(100, Number(s.used_percent) || 0)) }));
      if (smartPts.length < 2) {
        const waitMsg = isExt4EstDevice(dev)
          ? (isLifespanEstimateEnabled() ? "等待积累更多 ext4 估算样本以绘制磨损趋势…" : "等待积累更多 ext4 实测样本以绘制写入趋势…")
          : "等待积累更多 SMART 寿命样本以绘制百分比趋势…";
        if (els.wearChartHost) els.wearChartHost.innerHTML = '<div class="empty-inline">' + waitMsg + "</div>";
        if (els.wearLegendHost) els.wearLegendHost.innerHTML = "";
        if (els.wearTableWrap) els.wearTableWrap.innerHTML = "";
        if (els.wearWindowBadge) els.wearWindowBadge.textContent = "等待数据";
        return;
      }
      renderTimeSeriesCard({
        key: "wear",
        compact: false,
        chartHost: els.wearChartHost,
        legendHost: els.wearLegendHost,
        tableWrap: els.wearTableWrap,
        series: [{ name: "已用寿命 (" + devName + ")", color: "var(--cat-3)", isPrimary: true, points: smartPts }],
        unitType: "pct",
        xFormat: "date",
        windowBadge: els.wearWindowBadge,
        badgeText: "近 " + state.wearDays + " 天",
        yFixedMax: 100,
        thresholds: [
          { val: 80, color: "var(--warn)", label: "80% 偏高" },
          { val: 100, color: "var(--warn)", label: "100% 标称上限" },
        ],
        ariaLabel: devName + " 系统盘已用寿命百分比趋势图",
      });
      return;
    }

    const safeTierVal = (raw) => {
      const n = Number(raw) || 0;
      return n >= 1 && n <= 11 ? n : 0;
    };
    const series = [
      {
        name: "Type A (" + devName + ")",
        color: "var(--cat-3)",
        isPrimary: true,
        points: samples.map((s) => ({ t: s.time, val: safeTierVal(s.life_time_typ_a) })),
      },
      {
        name: "Type B (" + devName + ")",
        color: "var(--cat-4)",
        isPrimary: false,
        points: samples.map((s) => ({ t: s.time, val: safeTierVal(s.life_time_typ_b) })),
      },
    ];

    renderTimeSeriesCard({
      key: "wear",
      compact: false,
      chartHost: els.wearChartHost,
      legendHost: els.wearLegendHost,
      tableWrap: els.wearTableWrap,
      series,
      unitType: "tier",
      windowBadge: els.wearWindowBadge,
      badgeText: "近 " + state.wearDays + " 天",
      yFixedMax: 12,
      thresholds: [
        { val: 9, color: "var(--warn)", label: "9 档 (80% 偏高)" },
        { val: 11, color: "var(--warn)", label: "11 档 (超出标称)" },
      ],
      ariaLabel: devName + " JEDEC Type A 与 Type B 磨损档位趋势图",
    });
  }

  // ---------- Row 4: 诊断细节、系统负载曲线 & 磁盘 SMART ----------

  function formatFlashRefMeta(dev) {
    const fr = dev && dev.flash_ref;
    if (fr && fr.nand_type) {
      const tipParts = [fr.flash_spec || fr.nand_type];
      if (fr.part_number) tipParts.push("料号参考 " + fr.part_number);
      if (fr.recommended_endurance > 0) tipParts.push("建议主机等效耐写参考 " + fr.recommended_endurance + "×");
      if (fr.source_note) tipParts.push(fr.source_note);
      return {
        label: fr.nand_type + "（手册参考）",
        tip: tipParts.join(" · "),
        matched: true,
      };
    }
    return {
      label: "硬件未上报",
      tip: "JEDEC/SMART 协议不直接上报物理 NAND 颗粒类型，且当前型号未在内置公开芯片手册库中，不做猜测",
      matched: false,
    };
  }

  function renderDiagCard() {
    const dev = getActiveDevice();
    if (!els.diagBody || !els.diagBadge) return;
    const wasCopyFocused = Boolean(
      document.activeElement &&
      document.activeElement.id === "copyDiagRegBtn" &&
      els.diagBody.contains(document.activeElement)
    );
    const bindCopyBtn = (payload) => {
      const copyBtn = document.getElementById("copyDiagRegBtn");
      if (!copyBtn) return;
      copyBtn.addEventListener("click", () => copyText(payload, copyBtn));
      if (wasCopyFocused) copyBtn.focus({ preventScroll: true });
    };
    if (!dev) {
      if (els.diagCardTitle) els.diagCardTitle.textContent = "当前设备健康诊断与寄存器";
      els.diagBadge.className = "status-badge unknown";
      els.diagBadge.textContent = "无设备";
      els.diagBody.innerHTML = '<div class="empty-inline">没有检测到板载 eMMC 或已挂载系统盘，请确认 Compose 已开启 pid: host 与 privileged: true（无需手动挂载 /sys）。</div>';
      return;
    }

    let lvl = safeLevel(dev.health && dev.health.level);
    let badgeText = dev.health.level_label || LEVEL_LABEL[lvl];
    const sizeGB = dev.size_bytes ? (dev.size_bytes / 1e9).toFixed(dev.size_bytes < 100e9 ? 1 : 0) + " GB" : "—";
    const flashMeta = formatFlashRefMeta(dev);

    if (isExt4EstDevice(dev)) {
      const showEst = isLifespanEstimateEnabled();
      const isExt4Breaker = isExt4BreakerDevice(dev);
      if (els.diagCardTitle) els.diagCardTitle.textContent = "当前系统盘健康诊断（ext4 超级块）";
      const extWritten = Number(dev.ext4_total_written_bytes) || 0;
      const rated = (Number(dev.size_bytes) || 0) * state.enduranceFactor;
      const usedP = rated > 0 && extWritten > 0 ? Math.min(100, Math.round((extWritten / rated) * 100)) : null;
      const uLvl = !showEst ? (isExt4Breaker ? "warn" : "ok") : (usedP == null ? (isExt4Breaker ? "warn" : "unknown") : ((usedP >= 80 || isExt4Breaker) ? "warn" : "ok"));
      lvl = uLvl;
      badgeText = !showEst
        ? (isExt4Breaker ? "探测已熔断" : "ext4 实测追踪")
        : (usedP == null ? (isExt4Breaker ? "探测已熔断" : "待估算") : (usedP >= 100 ? "超出标称（估算）" : usedP >= 80 ? "磨损偏高（估算）" : (isExt4Breaker ? "探测已熔断" : "状态正常（估算）")));
      els.diagBadge.className = "status-badge " + lvl;
      els.diagBadge.innerHTML = levelIconSvg(lvl) + escapeHtml(badgeText);

      const ageTxt = dev.ext4_age_days >= 1
        ? Math.round(dev.ext4_age_days) + " 天" + (dev.ext4_created_at ? "（" + String(dev.ext4_created_at).slice(0, 10) + "）" : "")
        : "—";
      const dailyTxt = dev.ext4_daily_avg_bytes > 0 ? fmtBytesPerDay(dev.ext4_daily_avg_bytes) : "—";
      const extParts = dev.ext4_partitions || [];
      const topPart = extParts[0];
      const topTxt = topPart ? (topPart.mount_point || topPart.device) + " (" + Number(topPart.share_percent || 0).toFixed(1) + "%)" : "—";
      const dynHeadline = isExt4Breaker && dev.health && dev.health.headline
        ? dev.health.headline
        : (showEst
          ? ("该桥接系统盘无 SMART 透传，已基于 ext4 超级块建盘累计写入（" +
            fmtBytesTotal(extWritten) + (dev.ext4_age_days >= 1 ? " / 建盘约 " + Math.round(dev.ext4_age_days) + " 天" : "") +
            "），按当前 " + state.enduranceFactor + "× 主机等效耐写基准推算已用约 " + (usedP != null ? usedP + "%" : "—") + "。")
          : ("该桥接系统盘无 SMART 透传，当前通过 Linux ext4 超级块直接追踪跨重启累计写入（建盘累计 " +
            fmtBytesTotal(extWritten) + (dev.ext4_age_days >= 1 ? " / 建盘约 " + Math.round(dev.ext4_age_days) + " 天" : "") + "）。"));
      const dynAdvice = isExt4Breaker
        ? "单次 SMART 探测超时已自动熔断 24 小时避免反复触发链路复位；如需重新探测可在设置页调整 SMART 选项，照片与文件在独立硬盘存储池中。"
        : (showEst
          ? "主机等效基准已折算常见写放大（WAF），可在顶部主卡右上角「耐写基准」或「设置 → 监测告警」切换 500× / 1000× / 1500× / 3000× 动态重算；照片与个人文件在独立硬盘存储池中，不受系统盘直接影响。"
          : "当前仅展示 ext4 超级块实测累计写入与分区分布，不做主观倍数猜测；照片与个人文件保存在独立硬盘存储池中。");
      const copyPayload =
        "设备=" + dev.name + (dev.model ? " 型号=" + dev.model : "") +
        " 方式=" + (dev.transport_note || "ext4 超级块实测") +
        " 颗粒=" + flashMeta.label +
        " ext4_written=" + fmtBytesTotal(extWritten) +
        " age_days=" + Math.round(dev.ext4_age_days || 0) +
        " daily_avg=" + dailyTxt +
        (showEst ? (" est_used=" + (usedP != null ? usedP + "%(@" + state.enduranceFactor + "x)" : "N/A")) : "");
      const estBarHtml = showEst
        ? '<div class="dev-bars"><div class="bar-row"><span class="lab">保守估算已用</span><span class="bar-track"><span class="bar-fill ' + uLvl + '" style="width:' + (usedP != null ? Math.min(100, Math.max(usedP > 0 ? 4 : 0, usedP)).toFixed(1) : "0") + '%"></span></span><span class="val">' + escapeHtml(usedP != null ? usedP + "% (" + state.enduranceFactor + "×)" : "—") + "</span></div></div>"
        : "";

      const transportLabel = !showEst
        ? String(dev.transport_note || "桥接 eMMC（ext4 实测）").replace(/估算/g, "实测")
        : (dev.transport_note || "桥接 eMMC（ext4 实测）");
      els.diagBody.innerHTML =
        '<div class="diag-meta-grid">' +
          '<div class="diag-meta-item span-full"><span>型号</span><b>' + escapeHtml(dev.model || dev.name) + "</b></div>" +
          '<div class="diag-meta-item span-full"><span>接入形态</span><b>' + escapeHtml(transportLabel) + "</b></div>" +
          '<div class="diag-meta-item"><span>容量</span><b>' + escapeHtml(sizeGB) + "</b></div>" +
          '<div class="diag-meta-item" title="' + escapeHtml(flashMeta.tip) + '"><span>参考颗粒</span><b class="' + (flashMeta.matched ? "flash-matched" : "muted") + '">' + escapeHtml(flashMeta.label) + "</b></div>" +
          '<div class="diag-meta-item" title="来自 Linux /sys/fs/ext4 跨重启历史累计写入总量"><span>建盘累计写入</span><b>' + escapeHtml(fmtBytesTotal(extWritten)) + "</b></div>" +
          '<div class="diag-meta-item" title="取自主力 ext4 分区超级块 s_mkfs_time（分区格式化或出厂系统镜像构建时间，可能早于设备购买或首次激活日期）"><span>分区建盘时长</span><b>' + escapeHtml(ageTxt) + "</b></div>" +
          '<div class="diag-meta-item"><span>建盘折算日均</span><b>' + escapeHtml(dailyTxt) + "</b></div>" +
          '<div class="diag-meta-item"><span>主力写入分区</span><b>' + escapeHtml(topTxt) + "</b></div>" +
        "</div>" +
        estBarHtml +
        '<div class="dev-registers">' +
          '<div class="dev-reg-list"><span>来源 <code>/sys/fs/ext4</code></span><span>SMART <code>' + (isExt4Breaker ? "超时已熔断 24h" : "桥接不支持透传") + "</code></span></div>" +
          '<button class="copy-btn" type="button" id="copyDiagRegBtn">复制诊断</button>' +
        "</div>" +
        '<div class="diag-conclusion ' + lvl + '">' +
          "<strong>" + escapeHtml(dynHeadline) + "</strong>" +
          "<span>" + escapeHtml(dynAdvice) + "</span>" +
        "</div>";

      bindCopyBtn(copyPayload);
      return;
    }

    els.diagBadge.className = "status-badge " + lvl;
    els.diagBadge.innerHTML = levelIconSvg(lvl) + escapeHtml(badgeText);

    if (isSmartSystemDevice(dev)) {
      if (els.diagCardTitle) els.diagCardTitle.textContent = "当前系统盘健康诊断与 SMART";
      const usedP = dev.health && dev.health.used_percent >= 0 ? dev.health.used_percent : null;
      const uLvl = usedP == null ? "unknown" : (usedP >= 80 ? "warn" : "ok");
      const sp = dev.available_spare != null ? Math.min(100, Math.max(0, Number(dev.available_spare))) : null;
      const spLvl = sp == null ? "unknown" : (sp <= 10 ? "crit" : sp <= 20 ? "warn" : "ok");
      const ageTxt = dev.power_on_hours > 0
        ? fmtHoursAsAge(dev.power_on_hours) + (dev.power_on_hours >= 24 ? " (" + dev.power_on_hours.toLocaleString("en-US") + "h)" : "")
        : "—";
      const writtenTxt = dev.total_written_bytes > 0 ? fmtBytesTotal(dev.total_written_bytes) : "—";
      const tempErrTxt = (dev.temp_c > 0 ? dev.temp_c.toFixed(0) + " °C" : "—") + " · " + (dev.media_errors || 0) + " 错误";
      const modeDesc = [dev.transport_note, dev.role].filter(Boolean).join(" · ") || "系统盘";
      const critHex = "0x" + (Number(dev.critical_warning) || 0).toString(16).padStart(2, "0");
      const copyPayload =
        "设备=" + dev.name + (dev.role ? "(" + dev.role + ")" : "") +
        (dev.model ? " 型号=" + dev.model : "") +
        " 颗粒=" + flashMeta.label +
        " 方式=" + (dev.transport_note || dev.kind) +
        " used=" + (usedP != null ? usedP + "%" : "N/A") +
        (sp != null ? " spare=" + sp + "%" : "") +
        " written=" + writtenTxt +
        " hours=" + (dev.power_on_hours || 0) +
        " critical_warning=" + critHex +
        " media_errors=" + (dev.media_errors || 0) +
        " 结论=" + badgeText;

      els.diagBody.innerHTML =
        '<div class="diag-meta-grid">' +
          '<div class="diag-meta-item"><span>型号</span><b>' + escapeHtml(dev.model || dev.name) + "</b></div>" +
          '<div class="diag-meta-item"><span>容量</span><b>' + escapeHtml(sizeGB) + "</b></div>" +
          '<div class="diag-meta-item span-full"><span>接入形态</span><b>' + escapeHtml(modeDesc) + "</b></div>" +
          '<div class="diag-meta-item" title="' + escapeHtml(flashMeta.tip) + '"><span>参考颗粒</span><b class="' + (flashMeta.matched ? "flash-matched" : "muted") + '">' + escapeHtml(flashMeta.label) + "</b></div>" +
          '<div class="diag-meta-item"><span>历史累计写入</span><b>' + escapeHtml(writtenTxt) + "</b></div>" +
          '<div class="diag-meta-item"><span>已服役时长</span><b>' + escapeHtml(ageTxt) + "</b></div>" +
          '<div class="diag-meta-item"><span>温度 / 媒体错误</span><b>' + escapeHtml(tempErrTxt) + "</b></div>" +
        "</div>" +
        '<div class="dev-bars">' +
          '<div class="bar-row"><span class="lab">已用寿命</span><span class="bar-track"><span class="bar-fill ' + uLvl + '" style="width:' + (usedP != null ? Math.min(100, Math.max(usedP > 0 ? 4 : 0, usedP)).toFixed(1) : "0") + '%"></span></span><span class="val">' + escapeHtml(usedP != null ? usedP + "%" : "—") + "</span></div>" +
          '<div class="bar-row"><span class="lab">备用闪存块</span><span class="bar-track"><span class="bar-fill ' + spLvl + '" style="width:' + (sp != null ? sp.toFixed(1) : "0") + '%"></span></span><span class="val">' + escapeHtml(sp != null ? sp + "%" : "—") + "</span></div>" +
        "</div>" +
        '<div class="dev-registers">' +
          '<div class="dev-reg-list"><span>warning <code>' + escapeHtml(critHex) + "</code></span><span>used <code>" + escapeHtml(usedP != null ? usedP + "%" : "—") + "</code></span>" + (sp != null ? "<span>spare <code>" + sp + "%</code></span>" : "") + "</div>" +
          '<button class="copy-btn" type="button" id="copyDiagRegBtn">复制诊断</button>' +
        "</div>" +
        '<div class="diag-conclusion ' + lvl + '">' +
          "<strong>" + escapeHtml(dev.health.headline) + "</strong>" +
          (dev.health.advice ? "<span>" + escapeHtml(dev.health.advice) + "</span>" : "") +
        "</div>" +
        (dev.warnings && dev.warnings.length ? '<div class="dev-warn">' + dev.warnings.map((w) => "⚠ " + escapeHtml(w)).join("<br>") + "</div>" : "");

      bindCopyBtn(copyPayload);
      return;
    }

    if (els.diagCardTitle) els.diagCardTitle.textContent = "当前设备健康诊断与寄存器";
    const rawLife = dev.raw_life_time || "—";
    const rawPre = dev.raw_pre_eol_info || "—";
    const preLabel = dev.pre_eol_info >= 0 ? (PRE_EOL_LABEL[dev.pre_eol_info] || ("值 " + rawPre)) : "不支持";
    const mfrDisplay = dev.manufacturer_name
      ? (dev.manufacturer_id ? dev.manufacturer_name + " (" + dev.manufacturer_id + ")" : dev.manufacturer_name)
      : (dev.manufacturer_id || "未知");
    const copyPayload =
      "设备=" + dev.name + (dev.model ? " 型号=" + dev.model : "") +
      " 厂商=" + mfrDisplay +
      " 颗粒=" + flashMeta.label +
      (dev.firmware_rev ? " fw=" + dev.firmware_rev : "") +
      " life_time=" + rawLife + " (A=" + dev.life_time_typ_a + ", B=" + dev.life_time_typ_b + ")" +
      " pre_eol_info=" + rawPre + " 结论=" + badgeText;

    els.diagBody.innerHTML =
      '<div class="diag-meta-grid">' +
        '<div class="diag-meta-item"><span>型号</span><b>' + escapeHtml(dev.model || dev.name) + "</b></div>" +
        '<div class="diag-meta-item"><span>容量</span><b>' + escapeHtml(sizeGB) + "</b></div>" +
        '<div class="diag-meta-item"><span>厂商</span><b>' + escapeHtml(mfrDisplay) + "</b></div>" +
        '<div class="diag-meta-item" title="' + escapeHtml(flashMeta.tip) + '"><span>参考颗粒</span><b class="' + (flashMeta.matched ? "flash-matched" : "muted") + '">' + escapeHtml(flashMeta.label) + "</b></div>" +
        '<div class="diag-meta-item" title="取自 eMMC 芯片 CID 寄存器的闪存颗粒生产年月（MM/YYYY），通常早于 NAS 整机组装与购买日期"><span>芯片生产年月</span><b>' + escapeHtml(dev.manufacture_date || "—") + "</b></div>" +
        (dev.firmware_rev ? '<div class="diag-meta-item"><span>固件版本</span><b>' + escapeHtml(dev.firmware_rev) + "</b></div>" : (dev.serial ? '<div class="diag-meta-item"><span>序列号</span><b>' + escapeHtml(dev.serial) + "</b></div>" : "")) +
        '<div class="diag-meta-item"><span>官方备用块</span><b>' + escapeHtml(preLabel) + "</b></div>" +
        (dev.flash_ref && dev.flash_ref.part_number ? '<div class="diag-meta-item"><span>手册料号</span><b>' + escapeHtml(dev.flash_ref.part_number) + "</b></div>" : "") +
      "</div>" +
      '<div class="dev-bars">' +
        '<div class="bar-row"><span class="lab">高速缓存 (A)</span><span class="bar-track"><span class="bar-fill ' + lifeTierTone(dev.life_time_typ_a) + '" style="width:' + typWidth(dev.life_time_typ_a).toFixed(1) + '%"></span></span><span class="val">' + escapeHtml(typShort(dev.life_time_typ_a)) + "</span></div>" +
        '<div class="bar-row"><span class="lab">主存区 (B)</span><span class="bar-track"><span class="bar-fill ' + lifeTierTone(dev.life_time_typ_b) + '" style="width:' + typWidth(dev.life_time_typ_b).toFixed(1) + '%"></span></span><span class="val">' + escapeHtml(typShort(dev.life_time_typ_b)) + "</span></div>" +
      "</div>" +
      '<div class="dev-registers">' +
        '<div class="dev-reg-list"><span>life_time <code>' + escapeHtml(rawLife) + "</code></span><span>pre_eol <code>" + escapeHtml(rawPre) + "</code></span></div>" +
        '<button class="copy-btn" type="button" id="copyDiagRegBtn">复制寄存器</button>' +
      "</div>" +
      '<div class="diag-conclusion ' + lvl + '">' +
        "<strong>" + escapeHtml(dev.health.headline) + "</strong>" +
        (dev.health.advice ? "<span>" + escapeHtml(dev.health.advice) + "</span>" : "") +
      "</div>" +
      (dev.warnings && dev.warnings.length ? '<div class="dev-warn">' + dev.warnings.map((w) => "⚠ " + escapeHtml(w)).join("<br>") + "</div>" : "");

    bindCopyBtn(copyPayload);
  }

  function fmtUptime(sec) {
    if (!sec || sec <= 0) return "—";
    const d = Math.floor(sec / 86400);
    const h = Math.floor((sec % 86400) / 3600);
    const m = Math.floor((sec % 3600) / 60);
    if (d > 0) return d + " 天 " + h + " 小时";
    if (h > 0) return h + " 小时 " + m + " 分";
    return m + " 分钟";
  }

  function renderSystemLoadSection(sys) {
    if (!sys) return;

    const cpu = sys.cpu || {};
    const mem = sys.memory || {};
    const net = sys.network || {};
    const th = sys.thermal || {};
    const cores = cpu.cores || 0;

    if (els.sysUptimePill) {
      els.sysUptimePill.textContent = "已运行 " + fmtUptime(sys.uptime_seconds) + (cores ? " · " + cores + " 核" : "");
    }
    if (els.sysLoadAvgPill) {
      els.sysLoadAvgPill.textContent = cpu.available
        ? "排队负荷 " + (cpu.load_1 || 0).toFixed(2) + " / " + (cpu.load_5 || 0).toFixed(2) + " / " + (cpu.load_15 || 0).toFixed(2)
        : "排队负荷 —";
    }

    if (els.sysCpuVal) {
      if (cpu.available) {
        const pct = Math.max(0, Math.min(100, Number(cpu.usage_percent) || 0));
        const cLvl = pct >= 90 ? "crit" : pct >= 70 ? "warn" : pct >= 50 ? "amber" : "ok";
        const iow = Number(cpu.iowait_percent) || 0;
        els.sysCpuVal.textContent = pct.toFixed(1) + "%";
        els.sysCpuVal.className = "stat-big " + cLvl;
        if (els.sysCpuBarFill) {
          els.sysCpuBarFill.style.width = pct.toFixed(1) + "%";
          els.sysCpuBarFill.className = "budget-fill " + cLvl;
        }
        if (els.sysCpuCoresHint) els.sysCpuCoresHint.textContent = cores ? cores + " 核" : "在线";
        if (els.sysCpuBreakSub) {
          els.sysCpuBreakSub.textContent =
            "用户态 " + (cpu.user_percent || 0).toFixed(1) + "% · 系统 " + (cpu.system_percent || 0).toFixed(1) + "% · 磁盘等待 " + iow.toFixed(1) + "%" + (iow >= 15 ? "（硬盘偏忙）" : "");
        }
      } else {
        els.sysCpuVal.textContent = "--";
        els.sysCpuVal.className = "stat-big unknown";
        if (els.sysCpuBarFill) {
          els.sysCpuBarFill.style.width = "0%";
          els.sysCpuBarFill.className = "budget-fill unknown";
        }
        if (els.sysCpuCoresHint) els.sysCpuCoresHint.textContent = "未读取";
        if (els.sysCpuBreakSub) els.sysCpuBreakSub.textContent = cpu.note || "需要只读读取 /proc";
      }
    }

    if (els.sysMemVal) {
      if (mem.available) {
        const mpct = Math.max(0, Math.min(100, Number(mem.usage_percent) || 0));
        const mLvl = mpct >= 90 ? "crit" : mpct >= 80 ? "warn" : mpct >= 65 ? "amber" : "ok";
        els.sysMemVal.textContent = mpct.toFixed(1) + "%";
        els.sysMemVal.className = "stat-big " + mLvl;
        if (els.sysMemBarFill) {
          els.sysMemBarFill.style.width = mpct.toFixed(1) + "%";
          els.sysMemBarFill.className = "budget-fill " + mLvl;
        }
        const usedGB = (mem.used_mb / 1024).toFixed(2);
        const totGB = (mem.total_mb / 1024).toFixed(2);
        if (els.sysMemTotalHint) els.sysMemTotalHint.textContent = usedGB + " / " + totGB + " GB";
        if (els.sysMemDetailSub) {
          const cacheStr = mem.cached_mb != null ? "文件缓存 " + (mem.cached_mb / 1024).toFixed(2) + " GB" : "可用 " + ((mem.available_mb || 0) / 1024).toFixed(2) + " GB";
          const swapStr = mem.swap_total_mb > 0 ? " · 交换区 " + (mem.swap_used_mb || 0) + "/" + mem.swap_total_mb + " MB" : "";
          els.sysMemDetailSub.textContent = cacheStr + swapStr;
        }
      } else {
        els.sysMemVal.textContent = "--";
        els.sysMemVal.className = "stat-big unknown";
        if (els.sysMemBarFill) {
          els.sysMemBarFill.style.width = "0%";
          els.sysMemBarFill.className = "budget-fill unknown";
        }
        if (els.sysMemTotalHint) els.sysMemTotalHint.textContent = "未读取";
        if (els.sysMemDetailSub) els.sysMemDetailSub.textContent = mem.note || "需要只读读取 /proc";
      }
    }

    if (els.sysLoadVal) {
      if (cpu.available) {
        const l1 = Number(cpu.load_1) || 0;
        const cap = Math.max(1, cores || 4);
        const ratioPct = Math.round((l1 / cap) * 100);
        const lLvl = l1 >= cap * 1.5 ? "crit" : l1 >= cap * 0.85 ? "warn" : l1 >= cap * 0.6 ? "amber" : "ok";
        const feel = lLvl === "crit" ? "高负载" : lLvl === "warn" ? "偏忙" : lLvl === "amber" ? "中等" : "轻松";
        els.sysLoadVal.textContent = l1.toFixed(2);
        els.sysLoadVal.className = "stat-big " + lLvl;
        if (els.sysLoadBarFill) {
          els.sysLoadBarFill.style.width = Math.min(100, Math.max(0, ratioPct)) + "%";
          els.sysLoadBarFill.className = "budget-fill " + lLvl;
        }
        if (els.sysProcsHint) els.sysProcsHint.textContent = feel + " · 占 " + cap + " 核 " + ratioPct + "%";
        if (els.sysLoadSub) els.sysLoadSub.textContent = "5分钟 " + (cpu.load_5 || 0).toFixed(2) + " · 15分钟 " + (cpu.load_15 || 0).toFixed(2) + (cpu.total_procs ? " · 进程 " + cpu.total_procs : "");
      } else {
        els.sysLoadVal.textContent = "--";
        els.sysLoadVal.className = "stat-big unknown";
        if (els.sysLoadBarFill) {
          els.sysLoadBarFill.style.width = "0%";
          els.sysLoadBarFill.className = "budget-fill unknown";
        }
        if (els.sysProcsHint) els.sysProcsHint.textContent = "—";
        if (els.sysLoadSub) els.sysLoadSub.textContent = "等待 /proc/loadavg";
      }
    }

    if (els.sysNetRxVal && els.sysNetTxVal) {
      if (net.available) {
        els.sysNetRxVal.textContent = fmtBytesPerSec(net.rx_bytes_per_sec);
        els.sysNetTxVal.textContent = fmtBytesPerSec(net.tx_bytes_per_sec);
        if (els.sysNicHint) {
          const names = (net.interfaces || []).map((i) => i.name).join(", ");
          els.sysNicHint.textContent = names || "物理网卡";
        }
      } else {
        els.sysNetRxVal.textContent = "—";
        els.sysNetTxVal.textContent = "—";
        if (els.sysNicHint) els.sysNicHint.textContent = "未读取";
      }
    }

    const zones = th.zones || [];
    const fans = th.fans || [];
    if (els.sysTempSummarySub) {
      if (net.available) {
        const totalNet = (Number(net.rx_bytes_per_sec) || 0) + (Number(net.tx_bytes_per_sec) || 0);
        const nicCnt = (net.interfaces || []).length;
        els.sysTempSummarySub.textContent = "聚合吞吐 " + fmtBytesPerSec(totalNet) + (nicCnt ? " · " + nicCnt + " 个活动接口" : "");
      } else {
        els.sysTempSummarySub.textContent = (net && net.note) || "等待网卡采样";
      }
    }

    // 多系列实时负载与网络曲线
    const pts = sys.series || [];
    if (els.sysLoadChartHost) {
      const loadSeries = [
        { name: "CPU 总负载", color: "var(--cat-1)", isPrimary: true, points: pts.map((p) => ({ t: p.t, val: Number(p.cpu_pct) || 0 })) },
        { name: "用户态 User", color: "var(--cat-3)", isPrimary: false, points: pts.map((p) => ({ t: p.t, val: Number(p.user_pct) || 0 })) },
        { name: "I/O 等待 IOWait", color: "var(--cat-2)", isPrimary: false, points: pts.map((p) => ({ t: p.t, val: Number(p.iowait_pct) || 0 })) },
        { name: "内存占用率", color: "var(--cat-6)", isPrimary: false, points: pts.map((p) => ({ t: p.t, val: Number(p.mem_pct) || 0 })) },
      ];
      renderTimeSeriesCard({
        key: "sysload",
        compact: false,
        chartHost: els.sysLoadChartHost,
        legendHost: els.sysLoadLegendHost,
        tableWrap: els.sysLoadTableWrap,
        series: loadSeries,
        unitType: "pct",
        yFixedMax: 100,
        thresholds: [{ val: 80, color: "var(--warn)", label: "80% 高负载线" }],
        windowBadge: els.sysLoadWindowBadge,
        ariaLabel: "主机 CPU 与内存利用率实时多系列曲线",
      });
    }

    if (els.sysNetChartHost) {
      const netSeries = [
        { name: "下行接收 (RX)", color: "var(--cat-3)", isPrimary: true, points: pts.map((p) => ({ t: p.t, val: Number(p.rx_bps) || 0 })) },
        { name: "上行发送 (TX)", color: "var(--cat-1)", isPrimary: false, points: pts.map((p) => ({ t: p.t, val: Number(p.tx_bps) || 0 })) },
      ];
      renderTimeSeriesCard({
        key: "sysnet",
        compact: false,
        chartHost: els.sysNetChartHost,
        legendHost: els.sysNetLegendHost,
        tableWrap: els.sysNetTableWrap,
        series: netSeries,
        unitType: "bps",
        windowBadge: els.sysNetWindowBadge,
        ariaLabel: "主机网络接口实时吞吐速率曲线",
      });
    }

    renderThermalCard(zones, th && th.note);
    renderFansCard(fans, th && th.note);
  }

  function splitSensorName(raw) {
    const s = String(raw || "").trim();
    if (!s) return { title: "未知传感器", chip: "" };
    const idx = s.indexOf("·");
    if (idx > 0) {
      return {
        chip: s.slice(0, idx).trim(),
        title: s.slice(idx + 1).trim() || s,
      };
    }
    const sp = s.match(/^([a-zA-Z0-9_-]+)\s+((?:fan|temp|in|pwm)\d+)$/i);
    if (sp) {
      return {
        chip: sp[1],
        title: sp[2],
      };
    }
    return { title: s, chip: "" };
  }

  const THERMAL_COMPACT_LIMIT = 6;
  const CPU_CORE_ZONE_RE = /\bcore\s*\d+\b/i;

  function thermalZonePriority(z) {
    const temp = Number(z && z.temp_c) || 0;
    // 任何偏温/过热传感器（>= 65°C）永远置顶，确保折叠态绝不隐藏异常温区
    if (temp >= 65) return 0;
    const raw = String((z && z.name) || "").toLowerCase();
    if (raw.includes("package id") || raw.includes("cpu_thermal") || raw.includes("tctl") || raw.includes("tdie") || raw.includes("k10temp")) {
      return 10;
    }
    if (raw.includes("nvme") && raw.includes("composite")) {
      return 18;
    }
    if (/(?:nct\d|it8\d|f718|lm\d|pch|soc|主板|供电|vrm)/.test(raw) && !/\btemp[2-9]\b/.test(raw)) {
      return 24;
    }
    if (raw.includes("x86_pkg_temp") || raw.includes("tcpu")) {
      return 32;
    }
    if (CPU_CORE_ZONE_RE.test(raw)) {
      return 85;
    }
    if (raw.includes("nvme") && /sensor\s*\d/.test(raw)) {
      return 62;
    }
    if (/\btemp[2-9]\b/.test(raw)) {
      return 50;
    }
    if (raw.includes("acpitz") || raw.includes("int3400") || raw.includes("iwlwifi") || /\bsen\d\b/.test(raw)) {
      return 74;
    }
    return 42;
  }

  function rankThermalZones(zones) {
    const list = (zones || []).slice();
    // 若已存在明确的 CPU 封装主温区（如 coretemp Package id 0 / k10temp），把重复的 x86_pkg_temp / TCPU_PCI 降至主板/NVMe 之后，
    // 避免默认折叠的核心温区里 CPU 自己占满 3 个格子把主板芯片与 NVMe 挤到折叠区。
    const hasPrimaryPkg = list.some((z) => {
      const r = String((z && z.name) || "").toLowerCase();
      return r.includes("package id") || r.includes("cpu_thermal") || r.includes("tctl") || r.includes("tdie") || r.includes("k10temp");
    });
    const effPri = (z) => {
      const p = thermalZonePriority(z);
      if (hasPrimaryPkg && p === 32) return 58;
      return p;
    };
    return list.sort((a, b) => {
      const pa = effPri(a);
      const pb = effPri(b);
      if (pa !== pb) return pa - pb;
      const ta = Number(a && a.temp_c) || 0;
      const tb = Number(b && b.temp_c) || 0;
      if (tb !== ta) return tb - ta;
      return String((a && a.name) || "").localeCompare(String((b && b.name) || ""));
    });
  }

  function thermalProfile(temp) {
    if (temp >= 80) return { lvl: "crit", label: "过热" };
    if (temp >= 65) return { lvl: "warn", label: "偏温" };
    if (temp < 45) return { lvl: "ok", label: "凉爽" };
    return { lvl: "ok", label: "正常" };
  }

  const FAN_ARC_LEN = 205.25; // 240deg on r=49
  const FAN_CIRC = 307.88;

  function fanProfile(fan) {
    const r = Math.max(0, Number(fan && fan.rpm) || 0);
    const hasPwm = Boolean(fan && fan.has_pwm);
    const pwmRaw = hasPwm ? Math.max(0, Math.min(255, Math.round(Number(fan.pwm_raw) || 0))) : null;
    const pwmPct = hasPwm ? Math.max(0, Math.min(100, Math.round(Number(fan.pwm_percent) || 0))) : null;
    if (r <= 0) {
      return { rpm: 0, hasPwm, pwmRaw, ratio: 0, pct: hasPwm ? pwmPct : null, lvl: "unknown", label: "停转待机", dur: "0s", stopped: true };
    }
    // 叶片视觉动画周期仍按量化转速平滑展示，避免 10~30 RPM 微幅波动导致 CSS animation-duration 相位跳帧
    const quantRpm = Math.max(600, Math.round(r / 300) * 300);
    const dur = Math.max(0.6, Math.min(3.4, 2400 / quantRpm)).toFixed(2) + "s";
    if (!hasPwm) {
      // 未从内核 hwmon 读到真实 PWM 占空比时，严禁按固定上限转速推算假负载百分比或误标「高载强冷」
      return { rpm: r, hasPwm: false, pwmRaw: null, ratio: null, pct: null, lvl: "ok", label: "运转中", dur, stopped: false };
    }
    const ratio = pwmPct / 100;
    if (pwmPct < 50) {
      return { rpm: r, hasPwm: true, pwmRaw, ratio, pct: pwmPct, lvl: "ok", label: "静音低噪", dur, stopped: false };
    }
    if (pwmPct < 75) {
      return { rpm: r, hasPwm: true, pwmRaw, ratio, pct: pwmPct, lvl: "ok", label: "均衡散热", dur, stopped: false };
    }
    if (pwmPct < 92) {
      return { rpm: r, hasPwm: true, pwmRaw, ratio, pct: pwmPct, lvl: "warn", label: "高载强冷", dur, stopped: false };
    }
    return { rpm: r, hasPwm: true, pwmRaw, ratio, pct: pwmPct, lvl: "crit", label: "全速强冷", dur, stopped: false };
  }

  function buildFanTicksSvg() {
    let ticks = "";
    for (let i = 0; i <= 12; i++) {
      const deg = 150 + i * 20;
      const rad = (deg * Math.PI) / 180;
      const major = i % 3 === 0;
      const r1 = major ? 52.4 : 53.6;
      const r2 = major ? 56.0 : 55.6;
      const x1 = (58 + r1 * Math.cos(rad)).toFixed(1);
      const y1 = (58 + r1 * Math.sin(rad)).toFixed(1);
      const x2 = (58 + r2 * Math.cos(rad)).toFixed(1);
      const y2 = (58 + r2 * Math.sin(rad)).toFixed(1);
      ticks += '<line class="fan-tick' + (major ? " major" : "") + '" x1="' + x1 + '" y1="' + y1 + '" x2="' + x2 + '" y2="' + y2 + '"/>';
    }
    return ticks;
  }

  function buildFanBladesSvg() {
    // 7 片高风压后掠镰刀形工业扇叶（外缘半径 33.2，中央电机毂半径 13.5，严格遵循空气动力学后掠角）
    let blades = "";
    const count = 7;
    const d = "M 52.5 46.2 Q 54.7 34.2, 68.3 26.4 A 33.2 33.2 0 0 1 83.4 36.7 Q 67.4 37.0, 62.0 45.6 Z";
    for (let i = 0; i < count; i++) {
      const ang = (i * 360 / count).toFixed(2);
      blades += '<path class="fan-blade" d="' + d + '" transform="rotate(' + ang + ' 58 58)"/>';
    }
    return blades;
  }

  const FAN_TICKS_SVG = buildFanTicksSvg();
  const FAN_BLADES_SVG = buildFanBladesSvg();

  function buildFanModuleHtml(fan, idx) {
    const info = splitSensorName(fan.name);
    const prof = fanProfile(fan);
    const showGauge = prof.hasPwm && !prof.stopped;
    const dashOffset = !showGauge ? FAN_ARC_LEN : (FAN_ARC_LEN * (1 - Math.max(0.03, prof.ratio)));
    const activeSegs = !showGauge ? 0 : Math.max(1, Math.min(12, Math.round(prof.ratio * 12)));
    let segsHtml = "";
    for (let i = 0; i < 12; i++) {
      const tone = i >= 11 ? "crit" : i >= 9 ? "warn" : "ok";
      segsHtml += '<span class="fan-seg ' + tone + (i < activeSegs ? " is-on" : "") + '" data-seg-idx="' + i + '"></span>';
    }
    const pwmTitle = prof.hasPwm ? ("hwmon 真实 PWM 占空比：" + prof.pwmRaw + " / 255（" + prof.pct + "%）") : "";
    return (
      '<div class="fan-module ' + prof.lvl + '" data-fan-idx="' + idx + '" data-fan-key="' + escapeHtml(fan.name) + '">' +
        '<div class="fan-dial-wrap" aria-hidden="true">' +
          '<svg class="fan-dial-svg" viewBox="0 0 116 116">' +
            '<g class="fan-ticks">' + FAN_TICKS_SVG + "</g>" +
            '<circle class="fan-arc-bg" cx="58" cy="58" r="49" stroke-dasharray="' + FAN_ARC_LEN + " " + FAN_CIRC + '" transform="rotate(150 58 58)"/>' +
            '<circle class="fan-arc-fill ' + prof.lvl + '" data-role="arc" cx="58" cy="58" r="49" stroke-dasharray="' + FAN_ARC_LEN + " " + FAN_CIRC + '" stroke-dashoffset="' + dashOffset.toFixed(2) + '" style="opacity:' + (showGauge ? "1" : "0") + '" transform="rotate(150 58 58)"/>' +
            '<circle class="fan-shroud-outer" cx="58" cy="58" r="39"/>' +
            '<circle class="fan-shroud-cavity" cx="58" cy="58" r="35.6"/>' +
          "</svg>" +
          '<svg class="fan-impeller-svg' + (prof.stopped ? " is-stopped" : "") + '" data-role="rotor" viewBox="0 0 116 116" style="--fan-dur:' + prof.dur + '">' +
            FAN_BLADES_SVG +
            '<circle class="fan-hub-rim" cx="58" cy="58" r="13.8"/>' +
            '<circle class="fan-hub-core" cx="58" cy="58" r="10.8"/>' +
            '<circle class="fan-hub-groove" cx="58" cy="58" r="7.2"/>' +
            '<circle class="fan-hub-led ' + prof.lvl + '" data-role="led" cx="58" cy="58" r="2.6"/>' +
          "</svg>" +
        "</div>" +
        '<div class="fan-telemetry">' +
          '<div class="fan-head-row">' +
            '<div class="fan-name-group">' +
              '<span class="fan-name" title="' + escapeHtml(fan.name) + '">' + escapeHtml(info.title) + "</span>" +
              (info.chip ? '<span class="fan-chip-tag">' + escapeHtml(info.chip) + "</span>" : "") +
            "</div>" +
            '<span class="fan-state-pill ' + prof.lvl + '" data-role="state">' + escapeHtml(prof.label) + "</span>" +
          "</div>" +
          '<div class="fan-rpm-row">' +
            '<strong class="fan-rpm-num ' + prof.lvl + '" data-role="rpm">' + escapeHtml(prof.rpm.toLocaleString("en-US")) + "</strong>" +
            '<span class="fan-rpm-unit">RPM</span>' +
            '<span class="fan-duty-chip" data-role="pct"' + (prof.hasPwm ? ' title="' + escapeHtml(pwmTitle) + '"' : " hidden") + ">" + (prof.hasPwm ? ("PWM " + prof.pct + "%") : "") + "</span>" +
          "</div>" +
          '<div class="fan-meter-wrap" data-role="meter"' + (prof.hasPwm ? "" : " hidden") + ">" +
            '<div class="fan-seg-bar" data-role="segs">' + segsHtml + "</div>" +
            '<div class="fan-scale-labels"><span>静音</span><span>均衡</span><span>强冷</span></div>' +
          "</div>" +
          '<div class="fan-nopwm-note" data-role="nopwm"' + (prof.hasPwm ? " hidden" : "") + ">未暴露 PWM 占空比 · 仅展示实测转速</div>" +
        "</div>" +
      "</div>"
    );
  }

  function renderFansCard(fans, note) {
    const host = els.sysFansBody;
    if (!host) return;

    if (els.sysFanBadge) {
      if (fans.length) {
        const maxRpm = Math.max(...fans.map((f) => Number(f.rpm) || 0));
        els.sysFanBadge.textContent = fans.length + " 路 · 最高 " + maxRpm.toLocaleString("en-US") + " RPM";
      } else {
        els.sysFanBadge.textContent = "未接入";
      }
    }
    if (els.sysFanModeBadge) {
      if (fans.length) {
        const pwmFans = fans.filter((f) => f && f.has_pwm && (Number(f.rpm) || 0) > 0);
        if (pwmFans.length) {
          const topPwmFan = pwmFans.reduce((best, cur) => ((Number(cur.pwm_percent) || 0) > (Number(best.pwm_percent) || 0) ? cur : best), pwmFans[0]);
          const p = fanProfile(topPwmFan);
          els.sysFanModeBadge.textContent = p.stopped ? p.label : ("PWM " + p.pct + "% · " + p.label);
        } else {
          const anySpin = fans.some((f) => (Number(f && f.rpm) || 0) > 0);
          els.sysFanModeBadge.textContent = anySpin ? "运转中" : "停转待机";
        }
      } else {
        els.sysFanModeBadge.textContent = "独立温控";
      }
    }

    if (els.sysThermalFanGrid) {
      els.sysThermalFanGrid.classList.toggle("is-fan-compact", fans.length <= 1);
    }

    if (!fans.length) {
      delete host.dataset.fanSig;
      host.classList.remove("is-single");
      host.innerHTML =
        '<div class="fan-empty-card">' +
          '<div class="fan-empty-icon" aria-hidden="true">' +
            '<svg viewBox="0 0 116 116"><circle class="fan-shroud-outer" cx="58" cy="58" r="39"/><circle class="fan-shroud-cavity" cx="58" cy="58" r="35.6"/>' + FAN_BLADES_SVG + '<circle class="fan-hub-rim" cx="58" cy="58" r="13.8"/><circle class="fan-hub-core" cx="58" cy="58" r="10.8"/></svg>' +
          "</div>" +
          '<div class="fan-empty-copy">' +
            "<strong>未检测到可读的风扇转速传感器</strong>" +
            "<span>" + escapeHtml(note || "部分 NAS 机型由独立 EC/MCU 控制风扇，内核 hwmon 未暴露转速寄存器，不影响设备正常散热。") + "</span>" +
          "</div>" +
        "</div>";
      return;
    }

    host.classList.toggle("is-single", fans.length === 1);
    const sig = fans.map((f) => f.name + ":" + (f.has_pwm ? "1" : "0")).join("\x1f");
    if (host.dataset.fanSig !== sig) {
      host.dataset.fanSig = sig;
      host.innerHTML = fans.map((f, idx) => buildFanModuleHtml(f, idx)).join("");
      return;
    }

    // 原地增量刷新：保持叶片平滑旋转不跳帧
    fans.forEach((f, idx) => {
      const mod = host.querySelector('[data-fan-idx="' + idx + '"]');
      if (!mod) return;
      const prof = fanProfile(f);
      const showGauge = prof.hasPwm && !prof.stopped;
      mod.className = "fan-module " + prof.lvl;
      const arc = mod.querySelector('[data-role="arc"]');
      if (arc) {
        const dashOffset = !showGauge ? FAN_ARC_LEN : (FAN_ARC_LEN * (1 - Math.max(0.03, prof.ratio)));
        arc.setAttribute("class", "fan-arc-fill " + prof.lvl);
        arc.setAttribute("stroke-dashoffset", dashOffset.toFixed(2));
        arc.style.opacity = showGauge ? "1" : "0";
      }
      const rotor = mod.querySelector('[data-role="rotor"]');
      if (rotor) {
        rotor.classList.toggle("is-stopped", prof.stopped);
        if (rotor.style.getPropertyValue("--fan-dur") !== prof.dur) {
          rotor.style.setProperty("--fan-dur", prof.dur);
        }
      }
      const led = mod.querySelector('[data-role="led"]');
      if (led) led.setAttribute("class", "fan-hub-led " + prof.lvl);
      const stateEl = mod.querySelector('[data-role="state"]');
      if (stateEl) {
        stateEl.className = "fan-state-pill " + prof.lvl;
        stateEl.textContent = prof.label;
      }
      const rpmEl = mod.querySelector('[data-role="rpm"]');
      if (rpmEl) {
        rpmEl.className = "fan-rpm-num " + prof.lvl;
        rpmEl.textContent = prof.rpm.toLocaleString("en-US");
      }
      const pctEl = mod.querySelector('[data-role="pct"]');
      if (pctEl) {
        pctEl.hidden = !prof.hasPwm;
        if (prof.hasPwm) {
          pctEl.textContent = "PWM " + prof.pct + "%";
          pctEl.title = "hwmon 真实 PWM 占空比：" + prof.pwmRaw + " / 255（" + prof.pct + "%）";
        }
      }
      const meterEl = mod.querySelector('[data-role="meter"]');
      if (meterEl) meterEl.hidden = !prof.hasPwm;
      const nopwmEl = mod.querySelector('[data-role="nopwm"]');
      if (nopwmEl) nopwmEl.hidden = prof.hasPwm;
      const segWrap = mod.querySelector('[data-role="segs"]');
      if (segWrap && prof.hasPwm) {
        const activeSegs = !showGauge ? 0 : Math.max(1, Math.min(12, Math.round(prof.ratio * 12)));
        segWrap.querySelectorAll("[data-seg-idx]").forEach((s) => {
          const si = Number(s.getAttribute("data-seg-idx"));
          s.classList.toggle("is-on", si < activeSegs);
        });
      }
    });
  }

  function renderThermalCard(zones, note) {
    const ranked = rankThermalZones(zones || []);
    const hotCount = ranked.filter((z) => (Number(z.temp_c) || 0) >= 65).length;
    const compactLimit = Math.max(THERMAL_COMPACT_LIMIT, hotCount);
    const canCollapse = ranked.length > compactLimit;
    if (!canCollapse) state.thermalExpanded = false;
    const expanded = canCollapse && state.thermalExpanded;

    if (els.sysTempCountBadge) {
      els.sysTempCountBadge.textContent = ranked.length
        ? (canCollapse && !expanded
            ? "核心 " + compactLimit + " / 共 " + ranked.length + " 路"
            : ranked.length + " 个温区")
        : "未读取";
    }
    if (els.sysTempExpandBtn) {
      // 底部折叠栏已承载完整的展开/收起按钮与统计摘要，避免右上角与底部重复出现双按钮
      els.sysTempExpandBtn.hidden = true;
    }
    if (els.sysThermalFanGrid) {
      els.sysThermalFanGrid.classList.toggle("is-thermal-expanded", expanded);
    }
    if (els.sysTempBadge) {
      if (ranked.length) {
        const maxT = Math.max(...ranked.map((z) => Number(z.temp_c) || 0));
        els.sysTempBadge.textContent = "峰值 " + maxT.toFixed(1) + " °C";
      } else {
        els.sysTempBadge.textContent = "未读取";
      }
    }
    if (!els.sysTempBody) return;
    els.sysTempBody.classList.toggle("is-expanded", expanded);

    if (!ranked.length) {
      els.sysTempBody.innerHTML = '<div class="sys-unavailable">' + escapeHtml(note || "未发现可读取的温度传感器") + "</div>";
      if (els.sysTempFoldBar) {
        els.sysTempFoldBar.hidden = true;
        els.sysTempFoldBar.innerHTML = "";
      }
      return;
    }

    const shown = expanded ? ranked : ranked.slice(0, compactLimit);
    els.sysTempBody.classList.toggle("is-scrollable", !expanded && shown.length > THERMAL_COMPACT_LIMIT);
    const prevThermalScroll = els.sysTempBody.scrollTop;
    els.sysTempBody.innerHTML = shown.map((z) => {
      const temp = Number(z.temp_c) || 0;
      const prof = thermalProfile(temp);
      const info = splitSensorName(z.name);
      const srcLabel = info.chip || (z.source === "thermal" ? "thermal" : "hwmon");
      const widthPct = Math.min(100, Math.max(4, temp));
      return (
        '<div class="thermal-tile ' + prof.lvl + '">' +
          '<div class="thermal-tile-top">' +
            '<div class="thermal-name-wrap">' +
              '<span class="thermal-name" title="' + escapeHtml(z.name) + '">' + escapeHtml(info.title) + "</span>" +
              '<span class="thermal-src">' + escapeHtml(srcLabel) + "</span>" +
            "</div>" +
            '<div class="thermal-val-wrap">' +
              '<span class="thermal-state ' + prof.lvl + '">' + escapeHtml(prof.label) + "</span>" +
              '<strong class="thermal-val ' + prof.lvl + '">' + temp.toFixed(1) + '<span class="thermal-unit">°C</span></strong>' +
            "</div>" +
          "</div>" +
          '<div class="thermal-track-wrap">' +
            '<span class="thermal-track"><span class="thermal-fill ' + prof.lvl + '" style="width:' + widthPct.toFixed(1) + '%"></span></span>' +
            '<span class="thermal-mark m65" title="65 °C 偏温参考线"></span>' +
            '<span class="thermal-mark m80" title="80 °C 高温参考线"></span>' +
          "</div>" +
        "</div>"
      );
    }).join("");
    els.sysTempBody.scrollTop = prevThermalScroll;

    if (els.sysTempFoldBar) {
      const focusedFold = captureFocusKey(els.sysTempFoldBar, "data-action");
      if (!canCollapse) {
        els.sysTempFoldBar.hidden = true;
        els.sysTempFoldBar.innerHTML = "";
      } else {
        els.sysTempFoldBar.hidden = false;
        if (!expanded) {
          const hiddenList = ranked.slice(compactLimit);
          const hiddenCores = hiddenList.filter((z) => CPU_CORE_ZONE_RE.test(String(z.name || "")));
          let summary = "已折叠 " + hiddenList.length + " 路次级温区";
          if (hiddenCores.length > 0) {
            const coreTemps = hiddenCores.map((z) => Number(z.temp_c) || 0);
            const minC = Math.min(...coreTemps);
            const maxC = Math.max(...coreTemps);
            summary += " · 含 " + hiddenCores.length + " 颗 CPU 核心（" + minC.toFixed(1) + "~" + maxC.toFixed(1) + " °C）";
          } else {
            const maxH = Math.max(...hiddenList.map((z) => Number(z.temp_c) || 0));
            summary += "（最高 " + maxH.toFixed(1) + " °C，高温项已自动置顶）";
          }
          els.sysTempFoldBar.innerHTML =
            '<span class="thermal-fold-summary">' + escapeHtml(summary) + "</span>" +
            '<button class="thermal-fold-btn" type="button" data-action="toggle-thermal">展开全部 ' + ranked.length + " 路 ▾</button>";
        } else {
          els.sysTempFoldBar.innerHTML =
            '<span class="thermal-fold-summary">已展开全部 ' + ranked.length + " 路温区（按热度与核心部件排序，可滚动浏览）</span>" +
            '<button class="thermal-fold-btn" type="button" data-action="toggle-thermal">收起至核心 ' + compactLimit + " 路 ▴</button>";
        }
        restoreFocusKey(els.sysTempFoldBar, focusedFold);
      }
    }
  }

  function classifyDegradedDisk(d) {
    if (!d || d.available) return "";
    const sr = String(d.skip_reason || "").toLowerCase();
    if (sr === "breaker_timeout") return "breaker";
    if (sr === "breaker_unsupported" || sr === "unsupported") return "unsupported";
    if (sr === "excluded") return "excluded";
    if (sr === "usb_skipped") return "usb_skip";
    if (sr === "standby") return "standby";
    if (sr === "unauthorized" || sr === "no_smartctl") return "unauth";
    const h = String(d.health_headline || "");
    if (h.includes("熔断")) return "breaker";
    if (h.includes("排除")) return "excluded";
    if ((h.includes("USB") || h.includes("总线未确认")) && (h.includes("避让") || h.includes("跳过"))) return "usb_skip";
    if (h.includes("休眠")) return "standby";
    if (h.includes("不支持")) return "unsupported";
    return "unauth";
  }

  function renderDisksHealthSection(sys) {
    const grid = els.disksHealthGrid;
    const summaryEl = els.diskSummaryPills;
    if (!grid) return;

    const allDisks = (sys && sys.disks) || [];
    const okCnt = allDisks.filter((d) => d.available && safeLevel(d.health_level) === "ok").length;
    const warnCnt = allDisks.filter((d) => d.available && safeLevel(d.health_level) === "warn").length;
    const critCnt = allDisks.filter((d) => d.available && safeLevel(d.health_level) === "crit").length;
    const breakerCnt = allDisks.filter((d) => !d.available && classifyDegradedDisk(d) === "breaker").length;
    const skipCnt = allDisks.filter((d) => {
      if (d.available) return false;
      const c = classifyDegradedDisk(d);
      return c === "usb_skip" || c === "excluded";
    }).length;
    const standbyCnt = allDisks.filter((d) => !d.available && classifyDegradedDisk(d) === "standby").length;
    const unsupCnt = allDisks.filter((d) => !d.available && classifyDegradedDisk(d) === "unsupported").length;
    const unauthCnt = allDisks.filter((d) => {
      if (d.available) return false;
      const c = classifyDegradedDisk(d);
      return c !== "breaker" && c !== "usb_skip" && c !== "excluded" && c !== "standby" && c !== "unsupported";
    }).length;
    const temps = allDisks.filter((d) => d.available && d.temp_c > 0).map((d) => d.temp_c);

    if (summaryEl) {
      summaryEl.innerHTML =
        '<span class="mini-pill">共 ' + allDisks.length + " 块物理盘</span>" +
        (okCnt > 0 ? '<span class="status-badge ok">' + levelIconSvg("ok") + "良好 " + okCnt + "</span>" : "") +
        (warnCnt > 0 ? '<span class="status-badge warn">' + levelIconSvg("warn") + "预警 " + warnCnt + "</span>" : "") +
        (critCnt > 0 ? '<span class="status-badge crit">' + levelIconSvg("crit") + "高危 " + critCnt + "</span>" : "") +
        (breakerCnt > 0 ? '<span class="status-badge warn">' + levelIconSvg("warn") + "探测熔断 " + breakerCnt + "</span>" : "") +
        (temps.length ? '<span class="mini-pill">最高盘温 ' + Math.max(...temps).toFixed(0) + " °C</span>" : "") +
        (skipCnt > 0 ? '<span class="mini-pill">避让/排除 ' + skipCnt + "</span>" : "") +
        (standbyCnt > 0 ? '<span class="mini-pill">休眠 ' + standbyCnt + "</span>" : "") +
        (unsupCnt > 0 ? '<span class="mini-pill">不支持透传 ' + unsupCnt + "</span>" : "") +
        (unauthCnt > 0 ? '<span class="mini-pill">待授权 ' + unauthCnt + "</span>" : "");
    }

    if (!allDisks.length) {
      grid.innerHTML = '<article class="gpanel"><div class="empty-inline">未检测到独立物理磁盘（HDD / SATA SSD / NVMe）</div></article>';
      return;
    }

    const effDiskLevel = (d) => {
      if (d.available) return safeLevel(d.health_level || ((d.reallocated_sector_ct || d.pending_sector_ct) ? "warn" : "ok"));
      return classifyDegradedDisk(d) === "breaker" ? "warn" : "unknown";
    };

    const filtered = allDisks.filter((d) => {
      const k = (d.kind || "").toLowerCase();
      if (state.diskFilter === "ssd") return k.includes("nvme") || k.includes("ssd");
      if (state.diskFilter === "hdd") return k.includes("hdd");
      if (state.diskFilter === "issue") {
        const dl = effDiskLevel(d);
        return dl === "warn" || dl === "crit";
      }
      return true;
    }).slice().sort((a, b) => levelRank(effDiskLevel(b)) - levelRank(effDiskLevel(a)));

    if (!filtered.length) {
      grid.innerHTML = '<article class="gpanel"><div class="empty-inline">当前筛选条件下无匹配硬盘</div></article>';
      return;
    }

    const degradedBadges = {
      breaker: "探测熔断",
      excluded: "已排除",
      usb_skip: "USB 避让",
      standby: "休眠跳过",
      unsupported: "不支持透传",
      unauth: "待授权",
    };

    const focusedDiskBtn = captureFocusKey(grid, "data-view-disk-io");
    grid.innerHTML = filtered.map((d) => {
      const dClass = classifyDegradedDisk(d);
      const lvl = effDiskLevel(d);
      const badgeText = d.available
        ? (d.smart_passed === false ? "SMART 失败" : (LEVEL_LABEL[lvl] || "正常"))
        : (degradedBadges[dClass] || "基础读取");
      const kindLabel = (d.kind || "Disk") + (d.rpm ? " · " + d.rpm + " RPM" : "");
      const capStr = d.capacity_bytes > 0 ? fmtBytesTotal(d.capacity_bytes) : "—";
      const headline = d.health_headline || (d.available ? "SMART 健康状态良好" : "未授权读取 SMART 详情");

      let wearBlock = "";
      if (d.available && d.used_percent != null) {
        const rem = Math.max(0, 100 - d.used_percent);
        const wLvl = (d.available_spare != null && d.available_spare <= 10) ? "crit" : (d.used_percent >= 80 ? "warn" : "ok");
        wearBlock =
          '<div class="disk-wear-block">' +
            '<div class="disk-wear-head"><span>SSD 剩余健康' + (d.available_spare != null ? "（备用块 " + d.available_spare + "%）" : "") + "</span><b>余 " + rem + "% · 已用 " + d.used_percent + "%</b></div>" +
            '<span class="bar-track"><span class="bar-fill ' + wLvl + '" style="width:' + rem + '%"></span></span>' +
          "</div>";
      }

      let lifespanStrip = "";
      const isSsdEstSummary = Boolean((d.est_remain_days != null && Number(d.est_remain_days) > 0) || /预计还可服役|推算时长/.test(d.lifespan_summary || ""));
      if (d.available && d.lifespan_summary && (isLifespanEstimateEnabled() || !isSsdEstSummary)) {
        const tbwBadge = isLifespanEstimateEnabled() && d.est_total_tbw > 0 ? '<span class="tbw-chip">推算总耐写 ~' + d.est_total_tbw + " TBW</span>" : "";
        lifespanStrip =
          '<div class="disk-lifespan-strip">' +
            "<span>" + escapeHtml(d.lifespan_summary) + "</span>" +
            tbwBadge +
          "</div>";
      }

      const tWarnHDD = Number(state.settings && state.settings.temp_warn_hdd) || 52;
      const tWarnNVMe = Number(state.settings && state.settings.temp_warn_nvme) || 65;
      const tWarn = d.kind === "NVMe SSD" ? tWarnNVMe : tWarnHDD;
      const tCrit = tWarn + 10;
      const tempLvl = !d.temp_c ? "" : d.temp_c >= tCrit ? "crit" : d.temp_c >= tWarn ? "warn" : "ok";
      const ageLabel = d.power_on_hours > 0 ? fmtHoursAsAge(d.power_on_hours) : "—";
      const ageHoursSub = d.available && d.power_on_hours >= 24
        ? '<span class="disk-hours-sub">' + escapeHtml(d.power_on_hours.toLocaleString("en-US") + " 小时") + "</span>"
        : "";
      const ageTip = d.power_on_hours > 0 ? "累计通电 " + d.power_on_hours.toLocaleString("en-US") + " 小时" : "";
      const badRealloc = d.reallocated_sector_ct || 0;
      const badPend = d.pending_sector_ct || 0;
      const badUnc = d.uncorrectable_sector_ct || 0;
      const badDelta7 = (d.reallocated_delta_7d || 0) + (d.pending_delta_7d || 0) + (d.uncorrectable_delta_7d || 0);

      let thirdCellLabel = "历史累计写入";
      let thirdCellValHtml = escapeHtml(d.total_written_bytes > 0 ? fmtBytesTotal(d.total_written_bytes) : "—");
      let thirdCellCls = "";
      if (d.kind === "NVMe SSD") {
        thirdCellLabel = "累计写入 / 媒体错";
        if (d.available) {
          const wrStr = d.total_written_bytes > 0 ? fmtBytesTotal(d.total_written_bytes) : "—";
          const errCount = Number(d.media_errors) || 0;
          thirdCellValHtml = escapeHtml(wrStr + " · " + errCount + " 错");
          thirdCellCls = errCount > 0 ? "crit" : "ok";
        } else {
          thirdCellValHtml = "—";
          thirdCellCls = "";
        }
      } else if (d.kind === "SATA SSD") {
        thirdCellLabel = "累计写入 / 坏扇区";
        if (d.available) {
          const wrStr = d.total_written_bytes > 0 ? fmtBytesTotal(d.total_written_bytes) : "—";
          const badSum = badRealloc + badPend + badUnc;
          thirdCellValHtml = escapeHtml(wrStr + " · " + badSum + " 坏块") +
            (badDelta7 > 0 ? '<span class="disk-delta-pill">近7天 +' + badDelta7 + "</span>" : "");
          thirdCellCls = badUnc > 0 || badDelta7 >= 3 ? "crit" : (badSum > 0 || badDelta7 > 0 ? "warn" : "ok");
        } else {
          thirdCellValHtml = "—";
          thirdCellCls = "";
        }
      } else if (d.available) {
        thirdCellLabel = "坏扇区 (05/C5/C6)";
        thirdCellValHtml = escapeHtml(badRealloc + " / " + badPend + " / " + badUnc) +
          (badDelta7 > 0 ? '<span class="disk-delta-pill">近7天 +' + badDelta7 + "</span>" : "");
        thirdCellCls = badUnc > 0 || badDelta7 >= 3 ? "crit" : (badRealloc + badPend > 0 || badDelta7 > 0 ? "warn" : "ok");
      }

      let spinStrip = "";
      if (d.available && d.kind === "HDD" && (d.start_stop_count > 0 || d.load_cycle_count > 0 || d.power_cycle_count > 0)) {
        const lcDelta = d.load_cycle_delta_7d > 0 ? "（近7天 +" + d.load_cycle_delta_7d + "）" : "";
        const crcStr = d.udma_crc_error_ct > 0 ? " · 接口错(C7) " + d.udma_crc_error_ct : "";
        spinStrip =
          '<div class="disk-spin-strip">' +
            "<span>启停 " + (d.start_stop_count || 0).toLocaleString() + " 次 · 通电 " + (d.power_cycle_count || 0).toLocaleString() + " 次</span>" +
            "<span>磁头加载(C1) " + (d.load_cycle_count || 0).toLocaleString() + escapeHtml(lcDelta + crcStr) + "</span>" +
          "</div>";
      } else if (d.available && d.kind === "NVMe SSD" && (d.unsafe_shutdowns > 0 || d.power_cycle_count > 0)) {
        const pwrTxt = d.power_cycle_count > 0 ? "通电 " + Number(d.power_cycle_count).toLocaleString() + " 次" : "NVMe 健康遥测";
        const unsafeTxt = d.unsafe_shutdowns > 0 ? "异常断电 " + Number(d.unsafe_shutdowns).toLocaleString() + " 次" : "异常断电 0 次";
        spinStrip =
          '<div class="disk-spin-strip" title="NVMe SMART 记录的非正常断电/硬重启次数；偏高时建议确认 NAS 是否配备 UPS 保护">' +
            "<span>" + escapeHtml(pwrTxt) + "</span>" +
            "<span>" + escapeHtml(unsafeTxt) + "</span>" +
          "</div>";
      } else if (d.available && d.kind === "SATA SSD" && (d.power_cycle_count > 0 || d.udma_crc_error_ct > 0)) {
        const pwrTxt = d.power_cycle_count > 0 ? "通电 " + Number(d.power_cycle_count).toLocaleString() + " 次" : "SATA 接口遥测";
        const crcTxt = d.udma_crc_error_ct > 0 ? "接口错(C7) " + Number(d.udma_crc_error_ct).toLocaleString() : "接口错(C7) 0";
        spinStrip =
          '<div class="disk-spin-strip" title="SATA SMART 通电次数与接口 UDMA CRC 错误计数（非零通常与数据线或背板接触有关）">' +
            "<span>" + escapeHtml(pwrTxt) + "</span>" +
            "<span>" + escapeHtml(crcTxt) + "</span>" +
          "</div>";
      }

      return (
        '<article class="gpanel disk-health-card lvl-' + lvl + '">' +
          '<div class="disk-card-top">' +
            '<div class="disk-id-wrap">' +
              '<div class="disk-name-line">' +
                '<span class="disk-dev-name">' + escapeHtml(d.device) + "</span>" +
                '<span class="disk-kind-tag">' + escapeHtml(kindLabel) + "</span>" +
                (d.system_role ? '<span class="disk-sys-tag">' + escapeHtml(d.system_role) + "</span>" : "") +
                '<span class="mini-pill">' + escapeHtml(capStr) + "</span>" +
              "</div>" +
              '<span class="disk-model-sub" title="' + escapeHtml(d.model || d.device) + '">' + escapeHtml(d.model || "未报告型号") + "</span>" +
            "</div>" +
            '<span class="status-badge ' + lvl + '">' + levelIconSvg(lvl) + escapeHtml(badgeText) + "</span>" +
          "</div>" +
          '<div class="disk-headline ' + lvl + '">' + escapeHtml(headline) + "</div>" +
          wearBlock +
          lifespanStrip +
          '<div class="disk-kv-grid">' +
            '<div class="disk-kv-cell"><span>温度</span><b class="' + tempLvl + '">' + (d.available && d.temp_c > 0 ? d.temp_c.toFixed(0) + " °C" : "—") + "</b></div>" +
            '<div class="disk-kv-cell" title="' + escapeHtml(ageTip) + '"><span>已服役时长</span><b>' + escapeHtml(d.available ? ageLabel : "—") + ageHoursSub + "</b></div>" +
            '<div class="disk-kv-cell"><span>' + escapeHtml(thirdCellLabel) + '</span><b class="' + thirdCellCls + '">' + thirdCellValHtml + "</b></div>" +
          "</div>" +
          spinStrip +
          (!d.available && d.note ? '<div class="disk-degrade-note">' + escapeHtml(d.note) + "</div>" : "") +
          '<div class="disk-io-footer">' +
            "<span>实时读写 · 读 " + escapeHtml(fmtBytesPerSec(d.read_bytes_per_sec || 0)) + " · 写 " + escapeHtml(fmtBytesPerSec(d.write_bytes_per_sec || 0)) +
            (d.daily_write_avg_bytes > 0 ? " · 日均 " + escapeHtml(fmtBytesPerDay(d.daily_write_avg_bytes)) : "") + "</span>" +
            '<span class="head-tools"><span>' + escapeHtml(fmtIops(d.iops || 0)) + '</span><button class="disk-io-link-btn" type="button" data-view-disk-io="' + escapeHtml((d.device || "").replace(/^\/dev\//, "")) + '">日写入趋势</button></span>' +
          "</div>" +
        "</article>"
      );
    }).join("");

    grid.querySelectorAll("[data-view-disk-io]").forEach((btn) => {
      btn.addEventListener("click", () => {
        const short = btn.getAttribute("data-view-disk-io");
        if (!short) return;
        state.dailyIoDevice = short;
        syncDailyIoDeviceOptions();
        loadDailyIOOnly();
        const card = document.getElementById("dailyIoCard");
        const reduced = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
        if (card) card.scrollIntoView({ behavior: reduced ? "auto" : "smooth", block: "center" });
      });
    });
    restoreFocusKey(grid, focusedDiskBtn);
  }

  function renderSystemPanels(sys) {
    renderSystemLoadSection(sys);
    renderDisksHealthSection(sys);
    syncDailyIoDeviceOptions();
    if (!state.dailyIO && state.dailyIoDevice) {
      loadDailyIOOnly();
    }
  }

  // ---------- 历史热力图、12 月柱状图与事件流 ----------

  function renderTrendSummary(dailyStats, monthlyStats) {
    if (!els.trendSummaryPills) return;
    const dev = getActiveDevice();
    const isSmart = isSmartSystemDevice(dev);
    const hideExt4Wear = isExt4EstDevice(dev) && !isLifespanEstimateEnabled();
    const sampled = (dailyStats || []).filter((s) => Boolean(s.level));
    const critDays = sampled.filter((s) => s.level === "crit").length;
    const warnDays = hideExt4Wear ? 0 : sampled.filter((s) => s.level === "warn").length;
    let maxTier = 0;
    let maxUsed = -1;
    (dailyStats || []).forEach((s) => {
      if (s.life_time_typ_a > maxTier) maxTier = s.life_time_typ_a;
      if (s.used_percent != null && s.used_percent > maxUsed) maxUsed = s.used_percent;
    });
    (monthlyStats || []).forEach((s) => {
      if (s.life_time_typ_a > maxTier) maxTier = s.life_time_typ_a;
      if (s.used_percent != null && s.used_percent > maxUsed) maxUsed = s.used_percent;
    });

    const peakChip = hideExt4Wear
      ? '<span class="mini-pill">模式：ext4 客观追踪</span>'
      : isSmart
        ? '<span class="mini-pill">最高已用：' + escapeHtml(maxUsed >= 0 ? maxUsed + "%" : "—") + "</span>"
        : '<span class="mini-pill">最高档位：' + escapeHtml(maxTier > 0 ? typShort(maxTier) : "—") + "</span>";

    els.trendSummaryPills.innerHTML =
      '<span class="mini-pill">设备：' + escapeHtml(state.currentDevice || "—") + "</span>" +
      '<span class="mini-pill">近 90 天采样：' + sampled.length + " 天</span>" +
      peakChip +
      (critDays > 0 ? '<span class="status-badge crit">' + levelIconSvg("crit") + "高危 " + critDays + " 天</span>" : "") +
      (warnDays > 0 ? '<span class="status-badge warn">' + levelIconSvg("warn") + "关注 " + warnDays + " 天</span>" : "");
  }

  function renderHeatmap(stats) {
    const host = els.heatmapContainer;
    if (!host) return;
    if (!stats || !stats.length) {
      host.innerHTML = '<div class="empty-inline">暂无历史数据，请等待下一次扫描</div>';
      return;
    }
    const hideExt4Wear = isExt4EstDevice(getActiveDevice()) && !isLifespanEstimateEnabled();
    const normHeatLvl = (raw) => {
      if (!raw) return "none";
      const l = safeLevel(raw);
      return hideExt4Wear && l === "warn" ? "ok" : l;
    };

    const firstDate = new Date(stats[0].date + "T00:00:00");
    const firstDow = Number.isNaN(firstDate.getTime()) ? 0 : (firstDate.getDay() + 6) % 7;
    const slots = [];
    for (let i = 0; i < firstDow; i++) slots.push(null);
    stats.forEach((s) => slots.push(s));

    const weeks = Math.ceil(slots.length / 7);
    const cell = 15;
    const gap = 3;
    const step = cell + gap;
    const padL = 26;
    const padT = 18;
    const padR = 6;
    const padB = 4;
    const W = padL + weeks * step + padR;
    const H = padT + 7 * step + padB;

    const weekDayLabels = [{ row: 0, text: "一" }, { row: 2, text: "三" }, { row: 4, text: "五" }, { row: 6, text: "日" }];
    let svg = '<svg class="heatmap-svg" viewBox="0 0 ' + W + " " + H + '" role="group" aria-label="近 90 天每日健康状态热力图">';
    weekDayLabels.forEach((d) => {
      svg += '<text class="chart-tick" x="' + (padL - 8) + '" y="' + (padT + d.row * step + cell * 0.72) + '" text-anchor="end">' + d.text + "</text>";
    });

    let lastMonth = "";
    for (let col = 0; col < weeks; col++) {
      let colMonth = "";
      for (let row = 0; row < 7; row++) {
        const idx = col * 7 + row;
        const item = idx < slots.length ? slots[idx] : null;
        if (item && item.date) {
          const ym = item.date.slice(0, 7);
          if (ym !== lastMonth && (row === 0 || col === 0 || item.date.slice(8) === "01")) {
            colMonth = Number(item.date.slice(5, 7)) + "月";
            lastMonth = ym;
          }
          const x = padL + col * step;
          const y = padT + row * step;
          const lvl = normHeatLvl(item.level);
          const wearSuffix = hideExt4Wear
            ? " · ext4 实测采样"
            : item.life_time_typ_a > 0
              ? " · " + typShort(item.life_time_typ_a)
              : (item.used_percent != null ? " · 已用 " + item.used_percent + "%" : "");
          const tip = item.level
            ? item.date + " · " + (LEVEL_LABEL[lvl] || lvl) + wearSuffix
            : item.date + " · 无采样数据";
          svg +=
            '<rect class="heat-cell-rect" x="' + x + '" y="' + y + '" width="' + cell + '" height="' + cell + '"' +
            ' data-level="' + lvl + '" data-idx="' + idx + '" tabindex="0" aria-label="' + escapeHtml(tip) + '"></rect>';
        }
      }
      if (colMonth) {
        svg += '<text class="chart-tick" x="' + (padL + col * step) + '" y="12">' + escapeHtml(colMonth) + "</text>";
      }
    }
    const focusedHeat = captureFocusKey(host, "data-idx");
    dismissTooltipIfIn(host);
    svg += "</svg>";
    host.innerHTML = svg;

    host.querySelectorAll(".heat-cell-rect").forEach((rect) => {
      const idx = Number(rect.getAttribute("data-idx"));
      const item = slots[idx];
      if (!item) return;
      const lvl = normHeatLvl(item.level);
      const wearRow = hideExt4Wear
        ? (item.level ? '<div class="tt-row"><span class="tt-key">记录方式</span><span class="tt-val">ext4 实测采样</span></div>' : "")
        : item.life_time_typ_a > 0
          ? '<div class="tt-row"><span class="tt-key">最高档位</span><span class="tt-val">' + escapeHtml(typShort(item.life_time_typ_a)) + "</span></div>"
          : (item.used_percent != null ? '<div class="tt-row"><span class="tt-key">已用寿命</span><span class="tt-val">' + escapeHtml(item.used_percent + "%") + "</span></div>" : "");
      const html =
        '<div class="tt-head">' + escapeHtml(item.date) + "</div>" +
        '<div class="tt-row"><span class="tt-key">状态</span><span class="tt-val">' + escapeHtml(item.level ? (LEVEL_LABEL[lvl] || lvl) : "无采样数据") + "</span></div>" +
        wearRow;

      rect.addEventListener("pointerenter", (e) => showTooltip(e.clientX, e.clientY, html, host));
      rect.addEventListener("pointermove", (e) => showTooltip(e.clientX, e.clientY, html, host));
      rect.addEventListener("pointerleave", hideTooltip);
      rect.addEventListener("focus", () => showTooltipForEl(rect, html, host));
      rect.addEventListener("blur", hideTooltip);
    });
    restoreFocusKey(host, focusedHeat);
  }

  function renderMonthly(stats) {
    const host = els.monthlyChart;
    const tableWrap = els.monthlyTableWrap;
    if (!host) return;
    const activeDev = getActiveDevice();
    const isSmart = isSmartSystemDevice(activeDev);
    const hideExt4Wear = isExt4EstDevice(activeDev) && !isLifespanEstimateEnabled();
    if (els.monthlyChartTitle) {
      els.monthlyChartTitle.textContent = hideExt4Wear
        ? "近 12 个月系统盘追踪月度统计"
        : (isSmart ? "近 12 个月已用寿命月度统计（%）" : "近 12 个月磨损档位月度统计");
    }
    if (hideExt4Wear) {
      host.innerHTML = '<div class="empty-inline">当前为客观实测追踪模式，已隐去基于主观耐写倍数的 ext4 估算月度磨损柱图。</div>';
      if (tableWrap) tableWrap.innerHTML = "";
      return;
    }
    if (!stats || !stats.length) {
      host.innerHTML = '<div class="empty-inline">暂无历史数据，请等待下一次扫描</div>';
      if (tableWrap) tableWrap.innerHTML = "";
      return;
    }

    const W = 680;
    const H = 195;
    const padL = isSmart ? 44 : 38;
    const padR = 54;
    const padT = 16;
    const padB = 26;
    const plotW = W - padL - padR;
    const plotH = H - padT - padB;
    const maxVal = isSmart ? 100 : 11;
    const ticks = isSmart ? [0, 25, 50, 80, 100] : [0, 3, 6, 9, 11];
    const warnMark = isSmart ? 80 : 9;
    const critMark = isSmart ? 100 : 11;

    let gridSvg = "";
    ticks.forEach((tick) => {
      const y = padT + plotH * (1 - tick / maxVal);
      const isCrit = tick === critMark;
      const isWarn = tick === warnMark;
      if (isCrit || isWarn) {
        const col = "var(--warn)";
        gridSvg += '<line class="chart-ref-line" x1="' + padL + '" y1="' + y.toFixed(1) + '" x2="' + (W - padR) + '" y2="' + y.toFixed(1) + '" stroke="' + col + '"/>';
        gridSvg += '<text class="chart-ref-label" x="' + (W - padR + 6) + '" y="' + (y + 3.5).toFixed(1) + '" fill="' + col + '">' + (isSmart ? (isCrit ? "100% 标称" : "80% 偏高") : (isCrit ? "11 超标称" : "9 偏高")) + "</text>";
      } else {
        gridSvg += '<line class="' + (tick === 0 ? "chart-axis-line" : "chart-gridline") + '" x1="' + padL + '" y1="' + y.toFixed(1) + '" x2="' + (W - padR) + '" y2="' + y.toFixed(1) + '"/>';
      }
      gridSvg += '<text class="chart-tick" x="' + (padL - 8) + '" y="' + (y + 3.5).toFixed(1) + '" text-anchor="end">' + (isSmart ? tick + "%" : tick + (isCrit ? "+" : "")) + "</text>";
    });

    const slotW = plotW / stats.length;
    const barW = Math.min(24, Math.max(10, slotW * 0.46));
    let barsSvg = "";

    stats.forEach((s, idx) => {
      const cx = padL + slotW * (idx + 0.5);
      const bx = cx - barW / 2;
      const hasData = Boolean(s.level);
      const rawTier = s.life_time_typ_a != null && s.life_time_typ_a >= 1 && s.life_time_typ_a <= 11 ? s.life_time_typ_a : 0;
      const v = isSmart
        ? (s.used_percent != null && s.used_percent >= 0 ? s.used_percent : 0)
        : rawTier;
      const clampedV = Math.min(v, maxVal);
      const barH = hasData ? Math.max(6, (clampedV / maxVal) * plotH) : 0;
      const by = padT + plotH - barH;
      const lvl = hasData ? safeLevel(s.level) : "none";
      const fill = lvl === "crit" ? "var(--crit)" : lvl === "warn" ? "var(--warn)" : lvl === "ok" ? "var(--good)" : "var(--off)";

      if (hasData) {
        const r = Math.min(4, barW / 2, barH / 2);
        const path =
          "M " + bx.toFixed(1) + " " + (padT + plotH).toFixed(1) +
          " L " + bx.toFixed(1) + " " + (by + r).toFixed(1) +
          " Q " + bx.toFixed(1) + " " + by.toFixed(1) + " " + (bx + r).toFixed(1) + " " + by.toFixed(1) +
          " L " + (bx + barW - r).toFixed(1) + " " + by.toFixed(1) +
          " Q " + (bx + barW).toFixed(1) + " " + by.toFixed(1) + " " + (bx + barW).toFixed(1) + " " + (by + r).toFixed(1) +
          " L " + (bx + barW).toFixed(1) + " " + (padT + plotH).toFixed(1) + " Z";
        const ariaVal = isSmart ? ("已用 " + v + "%") : typLabel(s.life_time_typ_a);
        barsSvg += '<path class="month-bar-rect" d="' + path + '" fill="' + fill + '" data-m-idx="' + idx + '" tabindex="0" aria-label="' + escapeHtml(s.month + " " + ariaVal) + '"></path>';
        if (v >= warnMark) {
          barsSvg += '<text class="chart-tick" x="' + cx.toFixed(1) + '" y="' + (by - 4).toFixed(1) + '" text-anchor="middle">' + (isSmart ? v + "%" : v) + "</text>";
        }
      } else {
        barsSvg += '<line x1="' + bx.toFixed(1) + '" y1="' + (padT + plotH - 1) + '" x2="' + (bx + barW).toFixed(1) + '" y2="' + (padT + plotH - 1) + '" stroke="var(--axis)" stroke-width="2" stroke-dasharray="3 2"></line>';
        barsSvg += '<rect x="' + (cx - slotW / 2).toFixed(1) + '" y="' + padT + '" width="' + slotW.toFixed(1) + '" height="' + plotH + '" fill="transparent" data-m-idx="' + idx + '" tabindex="0" aria-label="' + escapeHtml(s.month + " 无数据") + '"></rect>';
      }

      const mm = s.month.slice(5);
      const label = idx === 0 || mm === "01" ? s.month.slice(2).replace("-", "/") : mm + "月";
      barsSvg += '<text class="chart-tick" x="' + cx.toFixed(1) + '" y="' + (H - 6) + '" text-anchor="middle">' + escapeHtml(label) + "</text>";
    });

    const focusedMon = captureFocusKey(host, "data-m-idx");
    dismissTooltipIfIn(host);
    host.innerHTML = '<svg class="svg-chart" viewBox="0 0 ' + W + " " + H + '" role="group" aria-label="近 12 个月磨损统计图">' + gridSvg + barsSvg + "</svg>";

    host.querySelectorAll("[data-m-idx]").forEach((el) => {
      const idx = Number(el.getAttribute("data-m-idx"));
      const s = stats[idx];
      if (!s) return;
      const lvl = s.level ? safeLevel(s.level) : "none";
      const valTxt = !s.level ? "—" : (isSmart ? (s.used_percent != null ? s.used_percent + "%" : "—") : typLabel(s.life_time_typ_a));
      const html =
        '<div class="tt-head">' + escapeHtml(s.month) + "</div>" +
        '<div class="tt-row"><span class="tt-key">状态</span><span class="tt-val">' + escapeHtml(s.level ? (LEVEL_LABEL[lvl] || lvl) : "无采样数据") + "</span></div>" +
        '<div class="tt-row"><span class="tt-key">' + (isSmart ? "已用寿命" : "磨损档位") + '</span><span class="tt-val">' + escapeHtml(valTxt) + "</span></div>";

      el.addEventListener("pointerenter", (e) => showTooltip(e.clientX, e.clientY, html, host));
      el.addEventListener("pointermove", (e) => showTooltip(e.clientX, e.clientY, html, host));
      el.addEventListener("pointerleave", hideTooltip);
      el.addEventListener("focus", () => showTooltipForEl(el, html, host));
      el.addEventListener("blur", hideTooltip);
    });
    restoreFocusKey(host, focusedMon);

    if (tableWrap) {
      tableWrap.innerHTML =
        '<table class="data-table"><thead><tr><th>月份</th><th>状态</th><th>' + (isSmart ? "最高已用寿命" : "最高磨损档位") + "</th></tr></thead><tbody>" +
        stats.map((s) => {
          const lvl = s.level ? safeLevel(s.level) : "unknown";
          const valTxt = !s.level ? "—" : (isSmart ? (s.used_percent != null ? s.used_percent + "%" : "—") : typLabel(s.life_time_typ_a));
          return "<tr><td>" + escapeHtml(s.month) + "</td><td>" + escapeHtml(s.level ? (LEVEL_LABEL[lvl] || lvl) : "无采样") + "</td><td>" + escapeHtml(valTxt) + "</td></tr>";
        }).join("") +
        "</tbody></table>";
    }
  }

  function renderEventList(events) {
    if (!els.eventList) return;
    if (!events || !events.length) {
      els.eventList.innerHTML = '<div class="empty-inline">暂无历史记录</div>';
      return;
    }
    const showEst = isLifespanEstimateEnabled();
    const devMap = {};
    (state.devices || []).forEach((d) => { if (d && d.name) devMap[d.name] = d; });
    els.eventList.innerHTML = events.map((ev) => {
      const evDev = devMap[ev.device] || null;
      const hideExt4Est = Boolean(evDev && isExt4EstDevice(evDev) && !showEst);
      let lvl = safeLevel(ev.level);
      if (hideExt4Est && lvl === "warn") lvl = "ok";
      const worstTyp = Math.max(
        ev.life_time_typ_a >= 1 && ev.life_time_typ_a <= 11 ? ev.life_time_typ_a : 0,
        ev.life_time_typ_b >= 1 && ev.life_time_typ_b <= 11 ? ev.life_time_typ_b : 0
      );
      const tierStr = hideExt4Est
        ? "ext4 实测"
        : (worstTyp > 0 ? typShort(worstTyp) : (ev.used_percent != null && ev.used_percent >= 0 ? "已用 " + ev.used_percent + "%" : ""));
      return (
        '<div class="event-row">' +
          '<span class="event-dot ' + lvl + '" aria-hidden="true"></span>' +
          '<span class="event-time">' + escapeHtml(fmtDateTime(ev.time)) + "</span>" +
          '<span class="event-dev" title="' + escapeHtml(ev.device) + '">' + escapeHtml(ev.device) + "</span>" +
          '<span class="event-msg">' +
            (tierStr ? '<span class="event-tier">' + escapeHtml(tierStr) + "</span>" : "") +
            '<span class="status-badge ' + lvl + '">' + levelIconSvg(lvl) + escapeHtml(LEVEL_LABEL[lvl]) + "</span>" +
          "</span>" +
        "</div>"
      );
    }).join("");
  }

  // ---------- 视图聚合渲染与接口请求 ----------

  function renderAllDeviceViews() {
    renderDevicePills();
    renderTopStats();
    renderDiskIOChartsAndPartitions();
    renderDiagCard();
  }

  let lastEventsKey = "";
  let lastHistoryDev = "";

  function loadEvents() {
    state.lastFetch.events = Date.now();
    const seq = ++state.eventsReqSeq;
    const target = state.eventScope === "current" && state.currentDevice ? state.currentDevice : "all";
    return fetch("/api/events/recent?device=" + encodeURIComponent(target) + "&limit=20", { cache: "no-store" })
      .then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); })
      .then((data) => {
        if (seq !== state.eventsReqSeq) return;
        lastEventsKey = target;
        state.lastEvents = data.events || [];
        renderEventList(state.lastEvents);
      })
      .catch(() => {
        if (seq !== state.eventsReqSeq) return;
        if (document.body.classList.contains("auth-locked")) return;
        if (lastEventsKey !== target && els.eventList) {
          els.eventList.innerHTML = '<div class="empty-inline">历史事件加载失败，稍后将自动重试</div>';
        }
      });
  }

  function loadDeviceHistoryAndStats() {
    const dev = state.currentDevice;
    if (state.historyAbort) state.historyAbort.abort();
    if (!dev) {
      lastHistoryDev = "";
      state.lastHistoryData = { samples: [], daily: [], monthly: [] };
      renderWearHistoryChart([]);
      renderTrendSummary([], []);
      renderHeatmap([]);
      renderMonthly([]);
      return loadDailyIOOnly();
    }

    const ac = typeof AbortController !== "undefined" ? new AbortController() : null;
    state.historyAbort = ac;
    const signal = ac ? ac.signal : undefined;
    state.lastFetch.history = Date.now();

    syncDailyIoDeviceOptions();
    const dailyTarget = state.dailyIoDevice || dev;
    const dioSeq = ++state.dailyIoReqSeq;
    const dioDays = state.dailyIoDays;
    const q = "device=" + encodeURIComponent(dev);
    const jsonOk = (r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); };
    return Promise.allSettled([
      fetch("/api/history?" + q + "&days=" + state.wearDays, { cache: "no-store", signal }).then(jsonOk),
      fetch("/api/stats/daily?" + q + "&days=90", { cache: "no-store", signal }).then(jsonOk),
      fetch("/api/stats/monthly?" + q + "&months=12", { cache: "no-store", signal }).then(jsonOk),
      fetch("/api/daily-io?device=" + encodeURIComponent(dailyTarget) + "&days=" + dioDays, { cache: "no-store", signal }).then(jsonOk),
    ]).then(([histRes, dailyRes, monthlyRes, dailyIoRes]) => {
      if (ac && ac.signal.aborted) return;
      if (document.body.classList.contains("auth-locked")) return;
      const sameDev = lastHistoryDev === dev;
      if (histRes.status === "fulfilled") {
        const samples = (histRes.value && histRes.value.samples) || [];
        state.lastHistoryData.samples = samples;
        renderWearHistoryChart(samples);
      } else if (!sameDev && els.wearChartHost) {
        els.wearChartHost.innerHTML = '<div class="empty-inline">磨损趋势加载失败，稍后将自动重试</div>';
      }
      const dStats = dailyRes.status === "fulfilled" ? ((dailyRes.value && dailyRes.value.stats) || []) : null;
      const mStats = monthlyRes.status === "fulfilled" ? ((monthlyRes.value && monthlyRes.value.stats) || []) : null;
      if (dStats) state.lastHistoryData.daily = dStats;
      if (mStats) state.lastHistoryData.monthly = mStats;
      if (dStats || mStats) {
        renderTrendSummary(dStats || [], mStats || []);
      }
      if (dStats) {
        renderHeatmap(dStats);
      } else if (!sameDev && els.heatmapContainer) {
        els.heatmapContainer.innerHTML = '<div class="empty-inline">热力图加载失败，稍后将自动重试</div>';
      }
      if (mStats) {
        renderMonthly(mStats);
      } else if (!sameDev && els.monthlyChart) {
        els.monthlyChart.innerHTML = '<div class="empty-inline">月度统计加载失败，稍后将自动重试</div>';
      }
      if (histRes.status === "fulfilled" || dStats || mStats) {
        lastHistoryDev = dev;
      }
      if (dioSeq === state.dailyIoReqSeq) {
        if (dailyIoRes.status === "fulfilled") {
          state.dailyIO = dailyIoRes.value;
          renderDailyIOChart(dailyIoRes.value);
        } else if ((!state.dailyIO || state.dailyIO.device !== dailyTarget) && els.dailyIoChartHost) {
          els.dailyIoChartHost.innerHTML = '<div class="empty-inline">每日写入数据加载失败，稍后将自动重试</div>';
        }
      }
    });
  }

  function loadWriters() {
    state.lastFetch.writers = Date.now();
    const seq = ++state.writersReqSeq;
    const period = state.writersPeriod || "live";
    return fetch("/api/writers?period=" + encodeURIComponent(period), { cache: "no-store" })
      .then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); })
      .then((data) => {
        if (seq !== state.writersReqSeq) return;
        state.writers = data;
        renderWriters(data);
      })
      .catch(() => {
        if (seq !== state.writersReqSeq) return;
        if (document.body.classList.contains("auth-locked")) return;
        if (!state.writers || state.writers.period !== period) {
          state.writers = null;
          if (els.writersBadge) els.writersBadge.textContent = "加载失败";
          if (els.writersListHost) {
            state.writersLastHtml = "";
            state.writersLastStructKey = "";
            els.writersListHost.innerHTML = '<div class="empty-inline">进程写入排行请求失败，稍后将自动重试</div>';
          }
        }
      });
  }

  function syncEnduranceSettingState() {
    const enabled = Boolean(els.setShowLifespan && els.setShowLifespan.checked);
    if (els.setEndurance) els.setEndurance.disabled = !enabled;
    if (els.setEnduranceRow) els.setEnduranceRow.classList.toggle("is-dimmed", !enabled);
    if (els.setEnduranceHint) {
      els.setEnduranceHint.textContent = enabled
        ? "已折算写放大（WAF）的主机可写容量倍数，未触发实测校准前用于保守估算"
        : "仅在开启上方「显示剩余寿命年限估算」后生效（已折算常见写放大 WAF）";
    }
  }

  function fillSettingsForm(st) {
    if (!st) return;
    if (els.setShowLifespan) els.setShowLifespan.checked = Boolean(st.show_lifespan_estimate);
    if (els.setEndurance) els.setEndurance.value = String(st.endurance_factor || 1000);
    syncEnduranceSettingState();
    if (els.setSpikeMult) els.setSpikeMult.value = String(st.spike_multiplier || 2.5);
    if (els.setDailyWarnGB) els.setDailyWarnGB.value = String(st.daily_write_warn_gb || 20);
    if (els.setTempHDD) els.setTempHDD.value = String(st.temp_warn_hdd || 52);
    if (els.setTempNVMe) els.setTempNVMe.value = String(st.temp_warn_nvme || 65);
    if (els.setStandby) els.setStandby.checked = Boolean(st.respect_standby);
    if (els.setSkipUSBSmart) els.setSkipUSBSmart.checked = st.skip_usb_smart !== false;
    if (els.setSmartExcludeDisks) {
      els.setSmartExcludeDisks.value = Array.isArray(st.smart_exclude_disks) ? st.smart_exclude_disks.join(", ") : "";
    }
    if (els.setRetentionDays) els.setRetentionDays.value = String(st.retention_days || 180);
    if (els.setFlushMin) els.setFlushMin.value = String(st.flush_interval_min || 5);
    if (els.setIdlePowerSave) els.setIdlePowerSave.checked = st.idle_power_save !== false;
    if (els.setEnableProcessIO) els.setEnableProcessIO.checked = st.enable_process_io !== false;
    if (els.setQuietAccessLog) els.setQuietAccessLog.checked = st.quiet_access_log !== false;
    if (els.setMaskHost) els.setMaskHost.checked = Boolean(st.report_mask_hostname);
    if (els.setMaskModel) els.setMaskModel.checked = Boolean(st.report_mask_model_tail);
  }

  function applySettingsToUi(st, opts) {
    if (!st) return;
    // Go 服务端对空 smart_exclude_disks 使用 omitempty 省略该字段，必须显式归一为空数组避免残留旧值
    state.settings = Object.assign({}, state.settings, st, {
      smart_exclude_disks: Array.isArray(st.smart_exclude_disks) ? st.smart_exclude_disks.slice() : [],
    });
    if ([500, 1000, 1500, 3000].includes(Number(st.endurance_factor))) {
      state.enduranceFactor = Number(st.endurance_factor);
      try { localStorage.setItem("eg-endurance-x", String(state.enduranceFactor)); } catch (e) {}
      if (els.enduranceSelect) {
        els.enduranceSelect.value = String(state.enduranceFactor);
        syncSelectFace(els.enduranceSelect, els.enduranceFace);
      }
    }
    if (opts && opts.preserveOpenForm) {
      if (els.setShowLifespan) els.setShowLifespan.checked = Boolean(state.settings.show_lifespan_estimate);
      syncEnduranceSettingState();
    } else {
      fillSettingsForm(state.settings);
    }
    if (els.reportMaskHostCheck) els.reportMaskHostCheck.checked = Boolean(state.settings.report_mask_hostname);
    if (els.reportMaskModelCheck) els.reportMaskModelCheck.checked = Boolean(state.settings.report_mask_model_tail);
  }

  function renderRuntimeDiag(rt) {
    if (!els.runtimeDiagStats || !rt) return;
    const heapMB = ((Number(rt.heap_alloc_bytes) || 0) / (1024 * 1024)).toFixed(1);
    const sysMB = ((Number(rt.sys_bytes) || 0) / (1024 * 1024)).toFixed(1);
    const dirP = fmtBytesParts(Number(rt.data_dir_bytes) || 0);
    const modeStr = rt.sampling_mode === "idle_powersave" ? "省电待机" : "实时活跃";
    els.runtimeDiagStats.textContent =
      "程序堆内存 " + heapMB + " MB（系统预留 " + sysMB + " MB）· 协程 " + (rt.num_goroutine || 0) +
      " · /data 历史总计 " + dirP.num + " " + dirP.unit +
      "（保留 " + (rt.retention_days || 180) + " 天 / 每 " + (rt.flush_interval_min || 5) + " 分钟落盘）· 当前模式：" + modeStr;
  }

  function loadRuntimeDiag() {
    return fetch("/api/runtime", { cache: "no-store" })
      .then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); })
      .then(renderRuntimeDiag)
      .catch(() => {});
  }

  function loadSettings() {
    return fetch("/api/settings", { cache: "no-store" })
      .then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); })
      .then((st) => {
        applySettingsToUi(st);
        renderDevicePills();
        renderTopStats();
        renderDiagCard();
        if (state.dailyIO) renderDailyIOChart(state.dailyIO);
        if (state.system) renderDisksHealthSection(state.system);
      })
      .catch(() => {});
  }

  function saveSettingsPayload(partial, opts) {
    const seq = ++state.settingsReqSeq;
    const prevRetention = state.settings.retention_days;
    const prevEndurance = state.settings.endurance_factor;
    const prevShowLifespan = Boolean(state.settings.show_lifespan_estimate);
    return fetch("/api/settings", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(partial || {}),
    })
      .then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); })
      .then((saved) => {
        if (seq !== state.settingsReqSeq || document.body.classList.contains("auth-locked")) {
          const supersededErr = new Error("superseded");
          supersededErr.superseded = true;
          throw supersededErr;
        }
        applySettingsToUi(saved, opts);
        renderDevicePills();
        renderTopStats();
        renderDiagCard();
        const activeDev = getActiveDevice();
        const lifespanChanged = Boolean(saved.show_lifespan_estimate) !== prevShowLifespan;
        if (lifespanChanged) {
          renderWearHistoryChart((state.lastHistoryData && state.lastHistoryData.samples) || []);
          renderTrendSummary((state.lastHistoryData && state.lastHistoryData.daily) || [], (state.lastHistoryData && state.lastHistoryData.monthly) || []);
          renderHeatmap((state.lastHistoryData && state.lastHistoryData.daily) || []);
          renderMonthly((state.lastHistoryData && state.lastHistoryData.monthly) || []);
          renderEventList(state.lastEvents || []);
        } else if (els.wearChartTitle && activeDev && isExt4EstDevice(activeDev)) {
          els.wearChartTitle.textContent = isLifespanEstimateEnabled()
            ? "系统盘估算磨损趋势（ext4 · 基准 " + state.enduranceFactor + "×）"
            : "系统盘 ext4 写入记录追踪";
        }
        if (state.dailyIO) renderDailyIOChart(state.dailyIO);
        if (state.system) renderDisksHealthSection(state.system);
        if (saved.endurance_factor !== prevEndurance || lifespanChanged) {
          loadHealth({ skipFollowups: true });
        }
        if (lifespanChanged) {
          loadSystem();
          loadDeviceHistoryAndStats();
          loadEvents();
        } else if (saved.retention_days !== prevRetention || (saved.endurance_factor !== prevEndurance && activeDev && isExt4EstDevice(activeDev))) {
          loadDeviceHistoryAndStats();
        }
        return saved;
      })
      .catch((err) => {
        if (seq !== state.settingsReqSeq || document.body.classList.contains("auth-locked")) {
          const supersededErr = new Error("superseded");
          supersededErr.superseded = true;
          throw supersededErr;
        }
        throw err;
      });
  }

  const LIFESPAN_CONFIRM_WAIT_SEC = 20;

  function clearLifespanCountdown() {
    if (state.lifespanCountdownTimer) {
      clearInterval(state.lifespanCountdownTimer);
      state.lifespanCountdownTimer = null;
    }
    state.lifespanCountdownLeft = 0;
    if (els.lifespanConfirmOkBtn) {
      els.lifespanConfirmOkBtn.textContent = "我已了解，确认开启";
      els.lifespanConfirmOkBtn.disabled = false;
      els.lifespanConfirmOkBtn.removeAttribute("aria-disabled");
    }
  }

  function startLifespanCountdown() {
    clearLifespanCountdown();
    const btn = els.lifespanConfirmOkBtn;
    if (!btn) return;
    state.lifespanCountdownLeft = LIFESPAN_CONFIRM_WAIT_SEC;
    btn.disabled = true;
    btn.setAttribute("aria-disabled", "true");
    btn.textContent = "请先仔细阅读说明（" + state.lifespanCountdownLeft + "s）";
    state.lifespanCountdownTimer = setInterval(() => {
      state.lifespanCountdownLeft = Math.max(0, state.lifespanCountdownLeft - 1);
      if (state.lifespanCountdownLeft > 0) {
        btn.textContent = "请先仔细阅读说明（" + state.lifespanCountdownLeft + "s）";
      } else {
        clearLifespanCountdown();
      }
    }, 1000);
  }

  function clearSmartRefreshTimers() {
    if (Array.isArray(state.smartRefreshTimers) && state.smartRefreshTimers.length) {
      state.smartRefreshTimers.forEach((id) => clearTimeout(id));
      state.smartRefreshTimers = [];
    }
  }

  function installLightDismissFallback(dialog) {
    if (!dialog || "closedBy" in HTMLDialogElement.prototype) return;
    const outside = (e) => {
      const r = dialog.getBoundingClientRect();
      return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
    };
    let downOut = false;
    dialog.addEventListener("pointerdown", (e) => { downOut = outside(e); });
    dialog.addEventListener("pointerup", (e) => {
      if (downOut && outside(e)) dialog.close();
      downOut = false;
    });
  }

  function setSettingsTab(tabKey) {
    const key = tabKey || "security";
    const tabs = Array.from(document.querySelectorAll("[data-settings-tab]"));
    const paneMap = {
      security: "settingsPaneSecurity",
      monitor: "settingsPaneMonitor",
      storage: "settingsPaneStorage",
      report: "settingsPaneReport",
    };
    tabs.forEach((btn) => {
      const active = btn.getAttribute("data-settings-tab") === key;
      btn.setAttribute("aria-selected", String(active));
      btn.tabIndex = active ? 0 : -1;
    });
    Object.keys(paneMap).forEach((k) => {
      const el = document.getElementById(paneMap[k]);
      if (el) el.hidden = k !== key;
    });
    if (els.settingsActionsRow) {
      els.settingsActionsRow.hidden = key === "security";
    }
    if (key === "security" && els.settingsStatus && !els.settingsStatus.textContent.startsWith("✓")) {
      els.settingsStatus.textContent = "";
      els.settingsStatus.className = "settings-status";
    }
  }

  function initSettingsModal() {
    const dialog = els.settingsModal;
    if (!dialog) return;
    installLightDismissFallback(dialog);

    const sTabs = Array.from(document.querySelectorAll("[data-settings-tab]"));
    sTabs.forEach((btn, idx) => {
      btn.addEventListener("click", () => {
        setSettingsTab(btn.getAttribute("data-settings-tab"));
      });
      btn.addEventListener("keydown", (e) => {
        if (e.key === "ArrowRight" || e.key === "ArrowLeft") {
          e.preventDefault();
          const next = sTabs[(idx + (e.key === "ArrowRight" ? 1 : sTabs.length - 1)) % sTabs.length];
          if (next) {
            next.focus();
            setSettingsTab(next.getAttribute("data-settings-tab"));
          }
        }
      });
    });

    const openSettingsDialog = (focusLifespan) => {
      if (els.settingsStatus) {
        els.settingsStatus.textContent = "";
        els.settingsStatus.className = "settings-status";
      }
      fillSettingsForm(state.settings);
      syncAuthSettingsUi(true);
      setSettingsTab(focusLifespan ? "monitor" : "security");
      nativeFetch("/api/auth/status", { cache: "no-store" })
        .then((r) => r.ok ? r.json() : null)
        .then((st) => {
          if (!st) return;
          applyAuthStatusPayload(st);
          if (!st.initialized) {
            lockToAuthGate("setup", { resetTriggered: Boolean(st.reset_triggered) });
            return;
          }
          if (st.enabled && !st.authenticated) {
            lockToAuthGate("login");
            return;
          }
          if (!state.auth.editingMode) {
            syncAuthSettingsUi(true);
          } else {
            renderAuthAuditLog();
          }
        })
        .catch(() => {});
      loadRuntimeDiag();
      if (typeof dialog.showModal === "function") {
        if (!dialog.open) dialog.showModal();
      } else {
        dialog.setAttribute("open", "");
      }
      if (focusLifespan && els.setShowLifespan) {
        try {
          els.setShowLifespan.scrollIntoView({ block: "center", behavior: "smooth" });
          els.setShowLifespan.focus();
        } catch (e) {}
      }
    };

    if (els.settingsBtn) {
      els.settingsBtn.addEventListener("click", () => openSettingsDialog(false));
    }

    document.addEventListener("click", (e) => {
      const btn = e.target && e.target.closest ? e.target.closest("[data-open-settings]") : null;
      if (!btn) return;
      openSettingsDialog(btn.getAttribute("data-open-settings") === "lifespan");
    });

    const confirmDialog = els.lifespanConfirmModal;
    if (confirmDialog) {
      installLightDismissFallback(confirmDialog);
      confirmDialog.addEventListener("close", clearLifespanCountdown);
      if (els.lifespanConfirmCancelBtn) {
        els.lifespanConfirmCancelBtn.addEventListener("click", () => {
          clearLifespanCountdown();
          if (typeof confirmDialog.close === "function") confirmDialog.close("cancel");
          else confirmDialog.removeAttribute("open");
        });
      }
      if (els.lifespanConfirmOkBtn) {
        els.lifespanConfirmOkBtn.addEventListener("click", () => {
          if (state.lifespanCountdownLeft > 0) return;
          clearLifespanCountdown();
          els.lifespanConfirmOkBtn.disabled = true;
          saveSettingsPayload({ show_lifespan_estimate: true }, { preserveOpenForm: true })
            .then(() => {
              if (els.setShowLifespan) els.setShowLifespan.checked = true;
              syncEnduranceSettingState();
              if (typeof confirmDialog.close === "function") confirmDialog.close("confirm");
              else confirmDialog.removeAttribute("open");
              if (els.settingsStatus) {
                els.settingsStatus.textContent = "✓ 已开启剩余寿命年限估算并立即生效";
                els.settingsStatus.className = "settings-status";
              }
            })
            .catch((err) => {
              if (err && err.superseded) return;
              if (typeof confirmDialog.close === "function") confirmDialog.close("error");
              else confirmDialog.removeAttribute("open");
              if (els.settingsStatus) {
                els.settingsStatus.textContent = "开启失败：" + (err.message || "请重试");
                els.settingsStatus.className = "settings-status err";
              }
            })
            .finally(() => {
              if (state.lifespanCountdownLeft <= 0) {
                els.lifespanConfirmOkBtn.disabled = false;
              }
            });
        });
      }
    }

    if (els.setShowLifespan) {
      els.setShowLifespan.addEventListener("change", () => {
        if (els.setShowLifespan.checked) {
          // 打开前先回退开关状态，必须经大白话确认弹窗强制 20 秒阅读倒计时后确认再勾选
          els.setShowLifespan.checked = false;
          syncEnduranceSettingState();
          if (confirmDialog) {
            if (typeof confirmDialog.showModal === "function") {
              if (!confirmDialog.open) confirmDialog.showModal();
            } else {
              confirmDialog.setAttribute("open", "");
            }
            startLifespanCountdown();
          }
        } else {
          syncEnduranceSettingState();
          els.setShowLifespan.disabled = true;
          saveSettingsPayload({ show_lifespan_estimate: false }, { preserveOpenForm: true })
            .then(() => {
              if (els.settingsStatus) {
                els.settingsStatus.textContent = "✓ 已关闭剩余寿命年限估算并立即生效";
                els.settingsStatus.className = "settings-status";
              }
            })
            .catch((err) => {
              if (err && err.superseded) return;
              els.setShowLifespan.checked = true;
              syncEnduranceSettingState();
              if (els.settingsStatus) {
                els.settingsStatus.textContent = "关闭失败：" + (err.message || "请重试");
                els.settingsStatus.className = "settings-status err";
              }
            })
            .finally(() => {
              els.setShowLifespan.disabled = false;
            });
        }
      });
    }

    if (els.pruneNowBtn) {
      els.pruneNowBtn.addEventListener("click", () => {
        els.pruneNowBtn.disabled = true;
        fetch("/api/maintenance/prune", { method: "POST", cache: "no-store" })
          .then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); })
          .then((rt) => {
            renderRuntimeDiag(rt);
            if (els.settingsStatus) {
              els.settingsStatus.textContent = "✓ 已完成过期数据整理与内存回收";
              els.settingsStatus.className = "settings-status";
            }
            loadDeviceHistoryAndStats();
          })
          .catch((err) => {
            if (els.settingsStatus) {
              els.settingsStatus.textContent = "整理失败：" + err.message;
              els.settingsStatus.className = "settings-status err";
            }
          })
          .finally(() => {
            els.pruneNowBtn.disabled = false;
          });
      });
    }

    if (els.settingsResetBtn) {
      els.settingsResetBtn.addEventListener("click", () => {
        fillSettingsForm({
          show_lifespan_estimate: false,
          endurance_factor: 1000,
          temp_warn_hdd: 52,
          temp_warn_nvme: 65,
          spike_multiplier: 2.5,
          daily_write_warn_gb: 20,
          respect_standby: true,
          skip_usb_smart: true,
          smart_exclude_disks: [],
          retention_days: 180,
          flush_interval_min: 5,
          idle_power_save: true,
          enable_process_io: true,
          quiet_access_log: true,
          report_mask_hostname: true,
          report_mask_model_tail: true,
        });
        if (els.settingsStatus) {
          els.settingsStatus.textContent = "已填回默认值，点击「保存配置」后生效";
          els.settingsStatus.className = "settings-status";
        }
      });
    }

    if (els.settingsForm) {
      els.settingsForm.addEventListener("submit", (e) => {
        e.preventDefault();
        const failNum = (el, msg) => {
          setSettingsTab("monitor");
          if (els.settingsStatus) {
            els.settingsStatus.textContent = msg;
            els.settingsStatus.className = "settings-status err";
          }
          if (el) {
            el.focus();
            if (typeof el.select === "function") el.select();
          }
        };
        const spikeVal = Number(els.setSpikeMult && els.setSpikeMult.value);
        if (!Number.isFinite(spikeVal) || spikeVal < 1.5 || spikeVal > 10) {
          failNum(els.setSpikeMult, "高写尖峰倍率需在 1.5 ~ 10 之间");
          return;
        }
        const dailyWarnVal = Number(els.setDailyWarnGB && els.setDailyWarnGB.value);
        if (!Number.isFinite(dailyWarnVal) || dailyWarnVal < 1 || dailyWarnVal > 2000) {
          failNum(els.setDailyWarnGB, "单日高写提示线需在 1 ~ 2000 GB 之间");
          return;
        }
        const tempHDDVal = Number(els.setTempHDD && els.setTempHDD.value);
        if (!Number.isFinite(tempHDDVal) || tempHDDVal < 35 || tempHDDVal > 70) {
          failNum(els.setTempHDD, "机械 / SATA 高温线需在 35 ~ 70 °C 之间");
          return;
        }
        const tempNVMeVal = Number(els.setTempNVMe && els.setTempNVMe.value);
        if (!Number.isFinite(tempNVMeVal) || tempNVMeVal < 45 || tempNVMeVal > 85) {
          failNum(els.setTempNVMe, "NVMe 固态高温线需在 45 ~ 85 °C 之间");
          return;
        }

        if (els.settingsSaveBtn) els.settingsSaveBtn.disabled = true;
        const next = {
          show_lifespan_estimate: Boolean(els.setShowLifespan && els.setShowLifespan.checked),
          endurance_factor: Number(els.setEndurance && els.setEndurance.value) || 1000,
          spike_multiplier: spikeVal,
          daily_write_warn_gb: Math.round(dailyWarnVal),
          temp_warn_hdd: Math.round(tempHDDVal),
          temp_warn_nvme: Math.round(tempNVMeVal),
          respect_standby: Boolean(els.setStandby && els.setStandby.checked),
          skip_usb_smart: Boolean(!els.setSkipUSBSmart || els.setSkipUSBSmart.checked),
          smart_exclude_disks: String((els.setSmartExcludeDisks && els.setSmartExcludeDisks.value) || "")
            .split(/[,，;\n]+/)
            .map((s) => s.trim())
            .filter(Boolean),
          retention_days: Number(els.setRetentionDays && els.setRetentionDays.value) || 180,
          flush_interval_min: Number(els.setFlushMin && els.setFlushMin.value) || 5,
          idle_power_save: Boolean(els.setIdlePowerSave && els.setIdlePowerSave.checked),
          enable_process_io: Boolean(els.setEnableProcessIO && els.setEnableProcessIO.checked),
          quiet_access_log: Boolean(els.setQuietAccessLog && els.setQuietAccessLog.checked),
          report_mask_hostname: Boolean(els.setMaskHost && els.setMaskHost.checked),
          report_mask_model_tail: Boolean(els.setMaskModel && els.setMaskModel.checked),
        };
        const prevExcludeKey = (Array.isArray(state.settings.smart_exclude_disks) ? state.settings.smart_exclude_disks : []).join(",");
        const tempChanged =
          Number(next.temp_warn_hdd) !== Number(state.settings.temp_warn_hdd) ||
          Number(next.temp_warn_nvme) !== Number(state.settings.temp_warn_nvme);
        const smartChanged =
          tempChanged ||
          Boolean(next.respect_standby) !== Boolean(state.settings.respect_standby) ||
          Boolean(next.skip_usb_smart) !== Boolean(state.settings.skip_usb_smart) ||
          next.smart_exclude_disks.join(",") !== prevExcludeKey;
        clearSmartRefreshTimers();
        saveSettingsPayload(next)
          .then(() => {
            if (els.settingsStatus) {
              els.settingsStatus.textContent = smartChanged
                ? "✓ 已保存到 /data/settings.json，正在刷新物理盘 SMART 状态"
                : "✓ 已保存到 /data/settings.json 并立即生效";
              els.settingsStatus.className = "settings-status";
            }
            // POST /api/settings 已在后端异步触发最新配置 SMART 复扫，这里仅轮询结果不重复传 refresh=1 避免二次扫盘
            loadSystem();
            if (smartChanged) {
              state.smartRefreshTimers.push(
                setTimeout(() => {
                  if (!document.body.classList.contains("auth-locked")) {
                    loadSystem();
                    loadHealth({ skipFollowups: true });
                  }
                }, 1500),
                setTimeout(() => {
                  if (!document.body.classList.contains("auth-locked")) {
                    loadSystem();
                    loadHealth({ skipFollowups: true });
                  }
                }, 4500)
              );
            }
            loadWriters();
            loadRuntimeDiag();
          })
          .catch((err) => {
            if (err && err.superseded) return;
            if (els.settingsStatus) {
              els.settingsStatus.textContent = "保存失败：" + err.message;
              els.settingsStatus.className = "settings-status err";
            }
          })
          .finally(() => {
            if (els.settingsSaveBtn) els.settingsSaveBtn.disabled = false;
          });
      });
    }
  }

  let lastStatusAnnouncement = "";
  function announceStatus(el, msg, isErr) {
    if (!el) return;
    let out = msg;
    if (out === lastStatusAnnouncement) out += "\u00A0";
    lastStatusAnnouncement = out;
    el.textContent = out;
    el.className = (el.id === "posterFeedback" || el.id === "textCopyFeedback" ? "report-feedback" : "settings-status") + (isErr ? " err" : "");
  }

  function downloadBlob(blob, filename) {
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 4000);
  }

  function initReportModal() {
    const dialog = els.reportModal;
    if (!dialog) return;
    installLightDismissFallback(dialog);

    const reportTabs = Array.from(document.querySelectorAll("[data-report-tab]"));
    const setTab = (tab) => {
      state.reportTab = tab;
      reportTabs.forEach((btn) => {
        const active = btn.getAttribute("data-report-tab") === tab;
        btn.setAttribute("aria-selected", String(active));
      });
      if (els.reportPosterPane) els.reportPosterPane.hidden = tab !== "poster";
      if (els.reportTextPane) els.reportTextPane.hidden = tab !== "text";
      if (els.posterThemeGroup) els.posterThemeGroup.hidden = tab !== "poster";
    };
    reportTabs.forEach((btn, idx) => {
      btn.addEventListener("keydown", (e) => {
        if (e.key === "ArrowRight" || e.key === "ArrowLeft") {
          e.preventDefault();
          const next = reportTabs[(idx + (e.key === "ArrowRight" ? 1 : -1) + reportTabs.length) % reportTabs.length];
          if (next) {
            next.focus();
            setTab(next.getAttribute("data-report-tab") || "poster");
          }
        }
      });
    });

    const setExportEnabled = (enabled) => {
      [
        els.downloadPosterPngBtn,
        els.copyPosterImgBtn,
        els.copyReportMdBtn,
        els.downloadReportMdBtn,
        els.downloadReportJsonBtn,
      ].forEach((b) => {
        if (b) b.disabled = !enabled;
      });
    };

    let themeRenderSeq = 0;
    const setPosterExportEnabled = (enabled) => {
      [els.downloadPosterPngBtn, els.copyPosterImgBtn].forEach((b) => {
        if (b) b.disabled = !enabled;
      });
    };
    const setTextExportEnabled = (enabled) => {
      [els.copyReportMdBtn, els.downloadReportMdBtn, els.downloadReportJsonBtn].forEach((b) => {
        if (b) b.disabled = !enabled;
      });
    };
    const clearPosterCanvas = () => {
      const c = els.reportPosterCanvas;
      if (!c) return;
      const ctx = c.getContext("2d");
      if (ctx) ctx.clearRect(0, 0, c.width, c.height);
    };

    const posterFrame = els.reportPosterCanvas ? els.reportPosterCanvas.parentElement : null;
    const setPosterLoading = (on) => {
      if (posterFrame) posterFrame.classList.toggle("is-loading", Boolean(on));
    };

    const setPosterTheme = (theme) => {
      state.posterTheme = theme;
      document.querySelectorAll("[data-poster-theme]").forEach((btn) => {
        btn.setAttribute("aria-pressed", String(btn.getAttribute("data-poster-theme") === theme));
      });
      if (state.reportData && els.reportPosterCanvas && window.NasVitalReport) {
        const tSeq = ++themeRenderSeq;
        setPosterExportEnabled(false);
        Promise.resolve(window.NasVitalReport.renderPoster(els.reportPosterCanvas, state.reportData, state.posterTheme))
          .then(() => {
            if (tSeq === themeRenderSeq && state.reportData) {
              setPosterLoading(false);
              setPosterExportEnabled(true);
            }
          })
          .catch((err) => {
            if (tSeq === themeRenderSeq) {
              setPosterLoading(false);
              announceStatus(els.posterFeedback, "渲染海报失败：" + (err && err.message ? err.message : "请重试"), true);
            }
          });
      }
    };

    const fetchAndRenderReport = () => {
      const maskHost = els.reportMaskHostCheck ? els.reportMaskHostCheck.checked : true;
      const maskModel = els.reportMaskModelCheck ? els.reportMaskModelCheck.checked : true;
      const qs = new URLSearchParams();
      if (state.currentDevice) qs.set("device", state.currentDevice);
      qs.set("mask_host", maskHost ? "1" : "0");
      qs.set("mask_model", maskModel ? "1" : "0");

      if (state.reportAbort) state.reportAbort.abort();
      const ac = typeof AbortController !== "undefined" ? new AbortController() : null;
      state.reportAbort = ac;
      const seq = ++state.reportReqSeq;
      ++themeRenderSeq;
      state.reportData = null;
      setExportEnabled(false);
      clearPosterCanvas();
      setPosterLoading(true);
      if (els.posterFeedback) { els.posterFeedback.textContent = ""; els.posterFeedback.className = "report-feedback"; }
      if (els.textCopyFeedback) { els.textCopyFeedback.textContent = ""; els.textCopyFeedback.className = "report-feedback"; }

      if (els.reportMarkdownCode) els.reportMarkdownCode.textContent = "正在生成脱敏体检报告…";
      return fetch("/api/report?" + qs.toString(), { cache: "no-store", signal: ac ? ac.signal : undefined })
        .then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); })
        .then(async (rep) => {
          if (seq !== state.reportReqSeq) return;
          state.reportData = rep;
          if (window.NasVitalReport) {
            if (els.reportMarkdownCode) {
              els.reportMarkdownCode.textContent = window.NasVitalReport.buildMarkdown(rep);
            }
            setTextExportEnabled(true);
            if (els.reportPosterCanvas) {
              const pSeq = ++themeRenderSeq;
              await window.NasVitalReport.renderPoster(els.reportPosterCanvas, rep, state.posterTheme);
              if (seq !== state.reportReqSeq || pSeq !== themeRenderSeq) return;
              setPosterLoading(false);
              setPosterExportEnabled(true);
            }
          } else {
            setPosterLoading(false);
            setExportEnabled(true);
          }
        })
        .catch((err) => {
          if (err && err.name === "AbortError") return;
          if (seq !== state.reportReqSeq) return;
          state.reportData = null;
          setExportEnabled(false);
          setPosterLoading(false);
          clearPosterCanvas();
          if (els.reportMarkdownCode) els.reportMarkdownCode.textContent = "拉取体检报告失败：" + err.message;
          announceStatus(els.posterFeedback, "拉取数据失败：" + err.message, true);
        });
    };

    if (els.reportBtn) {
      els.reportBtn.addEventListener("click", () => {
        state.reportData = null;
        setExportEnabled(false);
        if (els.reportMaskHostCheck) els.reportMaskHostCheck.checked = Boolean(state.settings.report_mask_hostname);
        if (els.reportMaskModelCheck) els.reportMaskModelCheck.checked = Boolean(state.settings.report_mask_model_tail);
        const curMode = document.documentElement.getAttribute("data-mode");
        setPosterTheme(curMode === "light" ? "ceramic" : "obsidian");
        setTab("poster");
        if (els.posterFeedback) els.posterFeedback.textContent = "";
        if (els.textCopyFeedback) els.textCopyFeedback.textContent = "";
        if (typeof dialog.showModal === "function") {
          if (!dialog.open) dialog.showModal();
        } else {
          dialog.setAttribute("open", "");
        }
        fetchAndRenderReport();
      });
    }

    document.querySelectorAll("[data-report-tab]").forEach((btn) => {
      btn.addEventListener("click", () => setTab(btn.getAttribute("data-report-tab") || "poster"));
    });
    document.querySelectorAll("[data-poster-theme]").forEach((btn) => {
      btn.addEventListener("click", () => setPosterTheme(btn.getAttribute("data-poster-theme") || "obsidian"));
    });
    if (els.reportMaskHostCheck) els.reportMaskHostCheck.addEventListener("change", fetchAndRenderReport);
    if (els.reportMaskModelCheck) els.reportMaskModelCheck.addEventListener("change", fetchAndRenderReport);

    const dateStamp = () => {
      const d = new Date();
      return d.getFullYear() + pad2(d.getMonth() + 1) + pad2(d.getDate());
    };

    if (els.downloadPosterPngBtn && els.reportPosterCanvas) {
      els.downloadPosterPngBtn.addEventListener("click", () => {
        els.reportPosterCanvas.toBlob((blob) => {
          if (!blob) {
            announceStatus(els.posterFeedback, "生成 PNG 失败，请重试", true);
            return;
          }
          downloadBlob(blob, "NasVital-体检海报-" + dateStamp() + ".png");
          announceStatus(els.posterFeedback, "✓ 已保存高清手机长图 PNG（可直发微信/论坛）", false);
        }, "image/png");
      });
    }

    if (els.copyPosterImgBtn && els.reportPosterCanvas) {
      els.copyPosterImgBtn.addEventListener("click", () => {
        if (!navigator.clipboard || typeof window.ClipboardItem === "undefined") {
          announceStatus(els.posterFeedback, "当前局域网 HTTP 环境不支持直拷图片，请点右侧「保存高清长图 PNG」", true);
          return;
        }
        els.reportPosterCanvas.toBlob((blob) => {
          if (!blob) {
            announceStatus(els.posterFeedback, "图片编码失败", true);
            return;
          }
          navigator.clipboard.write([new window.ClipboardItem({ "image/png": blob })])
            .then(() => announceStatus(els.posterFeedback, "✓ 已复制海报图片到剪贴板，可直接粘贴发送", false))
            .catch(() => announceStatus(els.posterFeedback, "浏览器未授权图片剪贴板（局域网 HTTP 常见），请直接下载 PNG", true));
        }, "image/png");
      });
    }

    if (els.copyReportMdBtn) {
      els.copyReportMdBtn.addEventListener("click", () => {
        const text = els.reportMarkdownCode ? els.reportMarkdownCode.textContent : "";
        if (!text) return;
        const onOk = () => announceStatus(els.textCopyFeedback, "✓ 已复制脱敏 Markdown 体检报告", false);
        const onFail = () => announceStatus(els.textCopyFeedback, "复制失败，请点击下载 Markdown 文件", true);
        if (navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(text).then(onOk).catch(() => {
            try { fallbackCopy(text, onOk); } catch (e) { onFail(); }
          });
        } else {
          try { fallbackCopy(text, onOk); } catch (e) { onFail(); }
        }
      });
    }

    if (els.downloadReportMdBtn) {
      els.downloadReportMdBtn.addEventListener("click", () => {
        const text = els.reportMarkdownCode ? els.reportMarkdownCode.textContent : "";
        if (!text) return;
        downloadBlob(new Blob([text], { type: "text/markdown;charset=utf-8" }), "NasVital-体检报告-" + dateStamp() + ".md");
        announceStatus(els.textCopyFeedback, "✓ 已下载脱敏 Markdown 报告", false);
      });
    }

    if (els.downloadReportJsonBtn) {
      els.downloadReportJsonBtn.addEventListener("click", () => {
        if (!state.reportData) return;
        const raw = JSON.stringify(state.reportData, null, 2);
        downloadBlob(new Blob([raw], { type: "application/json;charset=utf-8" }), "NasVital-体检快照-" + dateStamp() + ".json");
        announceStatus(els.textCopyFeedback, "✓ 已下载脱敏 JSON 快照", false);
      });
    }
  }

  function loadDiskIO() {
    state.lastFetch.io = Date.now();
    const seq = ++state.diskIoReqSeq;
    state.inFlight.io = true;
    return fetch("/api/diskio", { cache: "no-store" })
      .then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); })
      .then((data) => {
        if (seq !== state.diskIoReqSeq) return;
        state.diskIO = data.devices || [];
        renderTopStats();
        renderDiskIOChartsAndPartitions();
        markTick();
      })
      .catch(() => {})
      .finally(() => {
        if (seq === state.diskIoReqSeq) state.inFlight.io = false;
      });
  }

  function loadSystem(opts) {
    state.lastFetch.system = Date.now();
    const seq = ++state.systemReqSeq;
    state.inFlight.system = true;
    const url = opts && opts.refresh ? "/api/system?refresh=1" : "/api/system";
    return fetch(url, { cache: "no-store" })
      .then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); })
      .then((data) => {
        if (seq !== state.systemReqSeq) return;
        state.system = data;
        renderSystemPanels(data);
        markTick();
      })
      .catch(() => {
        if (seq !== state.systemReqSeq) return;
        if (document.body.classList.contains("auth-locked")) return;
        if (els.sysLoadChartHost && !state.system) {
          els.sysLoadChartHost.innerHTML = '<div class="empty-inline">系统负载接口请求失败，稍后将自动重试。</div>';
        }
      })
      .finally(() => {
        if (seq === state.systemReqSeq) state.inFlight.system = false;
      });
  }

  function pickInitialDevice(devices) {
    if (!devices || !devices.length) return null;
    if (state.currentDevice && devices.some((d) => d.name === state.currentDevice)) return state.currentDevice;
    // 默认选最差设备，若是同等正常/单盘则选第一块
    let worst = devices[0];
    devices.forEach((d) => {
      if (levelRank(d.health.level) > levelRank(worst.health.level)) worst = d;
    });
    return worst.name;
  }

  function applyHealthData(data, opts) {
    const prevDev = state.currentDevice;
    state.overall = data.overall || "unknown";
    state.generatedAt = data.generated_at;
    state.devices = data.devices || [];
    state.currentDevice = pickInitialDevice(state.devices);

    if (data.error) {
      setConn("warn", "扫描异常", "后端扫描出错：" + data.error);
    } else {
      setConn("ok", "已连接", "");
    }

    renderAllDeviceViews();
    if (els.lastScan) els.lastScan.textContent = fmtDateTime(data.generated_at);
    markTick();

    if (!(opts && opts.skipFollowups)) {
      if (state.lastFetch.history === 0 || prevDev !== state.currentDevice) {
        loadDeviceHistoryAndStats();
      }
      loadEvents();
    }
  }

  function loadHealth(opts) {
    state.lastFetch.health = Date.now();
    const seq = ++state.healthReqSeq;
    state.inFlight.health = true;
    return fetch("/api/health", { cache: "no-store" })
      .then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); })
      .then((d) => {
        if (seq !== state.healthReqSeq) return;
        applyHealthData(d, opts);
      })
      .catch((err) => {
        if (seq !== state.healthReqSeq) return;
        if (document.body.classList.contains("auth-locked") || String(err && err.message).includes("401")) return;
        setConn("crit", "连接断开", "暂时无法连接 NasVital 后端（" + err.message + "），将自动重试。");
      })
      .finally(() => {
        if (seq === state.healthReqSeq) state.inFlight.health = false;
      });
  }

  function refreshAllNow(forceScan) {
    if (document.body.classList.contains("auth-locked") || document.body.classList.contains("auth-checking")) {
      return Promise.resolve();
    }
    if (forceScan && els.scanBtn) {
      els.scanBtn.disabled = true;
      els.scanBtn.classList.add("is-spinning");
    }
    const scanSeq = forceScan ? ++state.healthReqSeq : 0;
    const healthPromise = forceScan
      ? fetch("/api/scan", { method: "POST", cache: "no-store" })
          .then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); })
          .then((d) => {
            if (scanSeq !== state.healthReqSeq) return;
            state.lastFetch.health = Date.now();
            applyHealthData(d, { skipFollowups: true });
          })
          .catch((err) => {
            if (scanSeq !== state.healthReqSeq) return;
            if (document.body.classList.contains("auth-locked") || String(err && err.message).includes("401")) return;
            setConn("crit", "连接断开", "手动扫描失败：" + err.message);
          })
      : loadHealth({ skipFollowups: true });

    const followUps = healthPromise.then(() => {
      if (document.body.classList.contains("auth-locked")) return;
      return Promise.all([loadDeviceHistoryAndStats(), loadEvents()]);
    });
    // forceScan 时 POST /api/scan 已在服务端触发 SMART 扫描，不并发传 ?refresh=1 避免双倍 smartctl 探测
    if (forceScan) {
      clearSmartRefreshTimers();
      state.smartRefreshTimers.push(
        setTimeout(() => { if (!document.body.classList.contains("auth-locked")) loadSystem(); }, 1800)
      );
    }
    return Promise.all([followUps, loadDiskIO(), loadSystem(), loadWriters()]).finally(() => {
      if (forceScan && els.scanBtn) {
        els.scanBtn.disabled = false;
        els.scanBtn.classList.remove("is-spinning");
      }
    });
  }

  function scheduleLiveLoop() {
    if (state.liveTimer) {
      clearInterval(state.liveTimer);
      state.liveTimer = null;
    }
    if (!state.liveEnabled || document.body.classList.contains("auth-locked") || document.body.classList.contains("auth-checking")) return;

    state.liveTimer = setInterval(() => {
      if (document.hidden || document.body.classList.contains("auth-locked") || document.body.classList.contains("auth-checking")) return;
      const now = Date.now();
      if (!state.inFlight.io) loadDiskIO();
      if (!state.inFlight.system) loadSystem();
      const writersMinGap = state.writersPeriod === "live" ? 0 : Math.max(15000, state.refreshMs * 3);
      if (writersMinGap === 0 || now - state.lastFetch.writers >= writersMinGap) {
        loadWriters();
      }
      if (!state.inFlight.health && now - state.lastFetch.health >= Math.max(15000, state.refreshMs * 3)) loadHealth();
      if (now - state.lastFetch.history >= 60000) loadDeviceHistoryAndStats();
    }, state.refreshMs);
  }

  function syncSelectFace(selectEl, faceEl) {
    if (!selectEl || !faceEl) return;
    const opt = selectEl.options[selectEl.selectedIndex];
    faceEl.textContent = opt ? opt.textContent : selectEl.value;
  }

  function initLiveControls() {
    try {
      const savedOn = localStorage.getItem("eg-live-on");
      if (savedOn === "false") state.liveEnabled = false;
      const savedMs = Number(localStorage.getItem("eg-refresh-ms"));
      if ([2000, 5000, 10000, 30000].includes(savedMs)) state.refreshMs = savedMs;
    } catch (e) {}

    const syncUi = () => {
      if (els.liveToggleBtn) {
        els.liveToggleBtn.classList.toggle("is-on", state.liveEnabled);
        els.liveToggleBtn.setAttribute("aria-pressed", String(state.liveEnabled));
        const lbl = els.liveToggleBtn.querySelector(".live-label");
        if (lbl) lbl.textContent = state.liveEnabled ? "实时" : "暂停";
      }
      if (els.refreshSelect) {
        els.refreshSelect.value = String(state.refreshMs);
        els.refreshSelect.disabled = !state.liveEnabled;
        syncSelectFace(els.refreshSelect, els.refreshFace);
      }
    };

    syncUi();

    if (els.liveToggleBtn) {
      els.liveToggleBtn.addEventListener("click", () => {
        state.liveEnabled = !state.liveEnabled;
        try { localStorage.setItem("eg-live-on", String(state.liveEnabled)); } catch (e) {}
        syncUi();
        if (state.liveEnabled) {
          loadDiskIO();
          loadSystem();
          loadWriters();
        }
        scheduleLiveLoop();
      });
    }

    if (els.refreshSelect) {
      els.refreshSelect.addEventListener("change", () => {
        const ms = Number(els.refreshSelect.value);
        syncSelectFace(els.refreshSelect, els.refreshFace);
        if ([2000, 5000, 10000, 30000].includes(ms)) {
          state.refreshMs = ms;
          try { localStorage.setItem("eg-refresh-ms", String(ms)); } catch (e) {}
          scheduleLiveLoop();
        }
      });
    }
  }

  // ---------- 交互绑定 ----------

  document.querySelectorAll("[data-daily-io-days]").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.dailyIoDays = Number(btn.getAttribute("data-daily-io-days")) || 30;
      document.querySelectorAll("[data-daily-io-days]").forEach((b) => {
        b.setAttribute("aria-pressed", String(b === btn));
      });
      loadDailyIOOnly();
    });
  });

  if (els.dailyIoDeviceSelect) {
    els.dailyIoDeviceSelect.addEventListener("change", () => {
      state.dailyIoDevice = els.dailyIoDeviceSelect.value || "";
      loadDailyIOOnly();
    });
  }

  document.querySelectorAll("[data-writers-period]").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.writersPeriod = btn.getAttribute("data-writers-period") || "live";
      document.querySelectorAll("[data-writers-period]").forEach((b) => {
        b.setAttribute("aria-pressed", String(b === btn));
      });
      loadWriters();
    });
  });

  document.querySelectorAll("[data-writers-target]").forEach((btn) => {
    btn.addEventListener("click", () => {
      setWritersTarget(btn.getAttribute("data-writers-target") || "sysdisk");
    });
  });

  if (els.writersListHost) {
    els.writersListHost.addEventListener("click", (e) => {
      const jumpBtn = e.target && e.target.closest ? e.target.closest("[data-jump-writers-target]") : null;
      if (!jumpBtn) return;
      setWritersTarget(jumpBtn.getAttribute("data-jump-writers-target") || "all");
    });
  }

  document.querySelectorAll("[data-wear-days]").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.wearDays = Number(btn.getAttribute("data-wear-days")) || 90;
      document.querySelectorAll("[data-wear-days]").forEach((b) => {
        b.setAttribute("aria-pressed", String(b === btn));
      });
      loadDeviceHistoryAndStats();
    });
  });

  document.querySelectorAll("[data-part-mode]").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.partCompareMode = btn.getAttribute("data-part-mode") || "24h";
      document.querySelectorAll("[data-part-mode]").forEach((b) => {
        b.setAttribute("aria-pressed", String(b === btn));
      });
      renderDiskIOChartsAndPartitions();
    });
  });

  if (els.bpsTableBtn && els.bpsTableWrap) {
    els.bpsTableBtn.addEventListener("click", () => {
      state.bpsTableOpen = !state.bpsTableOpen;
      els.bpsTableBtn.setAttribute("aria-expanded", String(state.bpsTableOpen));
      els.bpsTableWrap.hidden = !state.bpsTableOpen;
    });
  }
  if (els.iopsTableBtn && els.iopsTableWrap) {
    els.iopsTableBtn.addEventListener("click", () => {
      state.iopsTableOpen = !state.iopsTableOpen;
      els.iopsTableBtn.setAttribute("aria-expanded", String(state.iopsTableOpen));
      els.iopsTableWrap.hidden = !state.iopsTableOpen;
    });
  }
  if (els.dailyIoTableBtn && els.dailyIoTableWrap) {
    els.dailyIoTableBtn.addEventListener("click", () => {
      state.dailyIoTableOpen = !state.dailyIoTableOpen;
      els.dailyIoTableBtn.setAttribute("aria-expanded", String(state.dailyIoTableOpen));
      els.dailyIoTableWrap.hidden = !state.dailyIoTableOpen;
    });
  }
  if (els.wearTableBtn && els.wearTableWrap) {
    els.wearTableBtn.addEventListener("click", () => {
      state.wearTableOpen = !state.wearTableOpen;
      els.wearTableBtn.setAttribute("aria-expanded", String(state.wearTableOpen));
      els.wearTableWrap.hidden = !state.wearTableOpen;
    });
  }
  if (els.sysLoadTableBtn && els.sysLoadTableWrap) {
    els.sysLoadTableBtn.addEventListener("click", () => {
      state.sysLoadTableOpen = !state.sysLoadTableOpen;
      els.sysLoadTableBtn.setAttribute("aria-expanded", String(state.sysLoadTableOpen));
      els.sysLoadTableWrap.hidden = !state.sysLoadTableOpen;
    });
  }
  if (els.sysNetTableBtn && els.sysNetTableWrap) {
    els.sysNetTableBtn.addEventListener("click", () => {
      state.sysNetTableOpen = !state.sysNetTableOpen;
      els.sysNetTableBtn.setAttribute("aria-expanded", String(state.sysNetTableOpen));
      els.sysNetTableWrap.hidden = !state.sysNetTableOpen;
    });
  }
  const toggleThermalExpand = () => {
    state.thermalExpanded = !state.thermalExpanded;
    if (els.sysTempBody) els.sysTempBody.scrollTop = 0;
    if (state.system && state.system.thermal) {
      renderThermalCard(state.system.thermal.zones || [], state.system.thermal.note);
    }
  };
  if (els.sysTempExpandBtn) {
    els.sysTempExpandBtn.addEventListener("click", toggleThermalExpand);
  }
  if (els.sysTempFoldBar) {
    els.sysTempFoldBar.addEventListener("click", (e) => {
      const btn = e.target && e.target.closest ? e.target.closest('[data-action="toggle-thermal"]') : null;
      if (btn) toggleThermalExpand();
    });
  }
  document.querySelectorAll("[data-disk-filter]").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.diskFilter = btn.getAttribute("data-disk-filter") || "all";
      document.querySelectorAll("[data-disk-filter]").forEach((b) => {
        b.setAttribute("aria-pressed", String(b === btn));
      });
      renderDisksHealthSection(state.system);
    });
  });
  if (els.monthlyTableToggle && els.monthlyTableWrap) {
    els.monthlyTableToggle.addEventListener("click", () => {
      state.monthlyTableOpen = !state.monthlyTableOpen;
      els.monthlyTableToggle.setAttribute("aria-expanded", String(state.monthlyTableOpen));
      els.monthlyTableWrap.hidden = !state.monthlyTableOpen;
    });
  }

  try {
    const savedEx = Number(localStorage.getItem("eg-endurance-x"));
    if ([500, 1000, 1500, 3000].includes(savedEx)) state.enduranceFactor = savedEx;
  } catch (e) {}
  if (els.enduranceSelect) {
    els.enduranceSelect.value = String(state.enduranceFactor);
    syncSelectFace(els.enduranceSelect, els.enduranceFace);
    els.enduranceSelect.addEventListener("change", () => {
      const val = Number(els.enduranceSelect.value);
      syncSelectFace(els.enduranceSelect, els.enduranceFace);
      if ([500, 1000, 1500, 3000].includes(val)) {
        const prevVal = state.enduranceFactor;
        state.enduranceFactor = val;
        try { localStorage.setItem("eg-endurance-x", String(val)); } catch (e) {}
        renderDevicePills();
        renderTopStats();
        renderDiagCard();
        const activeDev = getActiveDevice();
        if (els.wearChartTitle && activeDev && isExt4EstDevice(activeDev)) {
          els.wearChartTitle.textContent = isLifespanEstimateEnabled()
            ? "系统盘估算磨损趋势（ext4 · 基准 " + state.enduranceFactor + "×）"
            : "系统盘 ext4 写入记录追踪";
        }
        saveSettingsPayload({ endurance_factor: val }).catch((err) => {
          if (err && err.superseded) return;
          if (state.enduranceFactor === val) {
            state.enduranceFactor = prevVal;
            try { localStorage.setItem("eg-endurance-x", String(prevVal)); } catch (e) {}
            if (els.enduranceSelect) {
              els.enduranceSelect.value = String(prevVal);
              syncSelectFace(els.enduranceSelect, els.enduranceFace);
            }
            renderDevicePills();
            renderTopStats();
            renderDiagCard();
          }
          if (document.body.classList.contains("auth-locked")) return;
          setConn("warn", "配置保存失败", "耐写基准未保存到服务端（" + (err && err.message ? err.message : "请重试") + "）");
        });
      }
    });
  }

  if (els.eventScopeAll && els.eventScopeCurrent) {
    const setScope = (scope) => {
      state.eventScope = scope;
      els.eventScopeAll.setAttribute("aria-pressed", String(scope === "all"));
      els.eventScopeCurrent.setAttribute("aria-pressed", String(scope === "current"));
      loadEvents();
    };
    els.eventScopeAll.addEventListener("click", () => setScope("all"));
    els.eventScopeCurrent.addEventListener("click", () => setScope("current"));
  }

  if (els.scanBtn) els.scanBtn.addEventListener("click", () => refreshAllNow(true));
  if (els.connRetryBtn) els.connRetryBtn.addEventListener("click", () => refreshAllNow(false));

  // ---------- 访问安全与密码登录门户（首次部署初始化 / 密码登录 / 忘记密码重置 / 设置页开关） ----------

  function shakeAuthCard() {
    if (!els.authCard) return;
    els.authCard.classList.remove("is-shaking");
    void els.authCard.offsetWidth;
    els.authCard.classList.add("is-shaking");
  }

  function updateAuthVerBadge(ver) {
    if (!els.authVerBadge) return;
    const s = String(ver || "dev");
    els.authVerBadge.textContent = /^v/i.test(s) ? s : "v" + s;
  }

  function updateAuthThemeBtnLabel() {
    if (!els.authThemeToggleText) return;
    const mode = document.documentElement.getAttribute("data-mode");
    els.authThemeToggleText.textContent = mode === "dark" ? "切至浅色" : "切至深色";
  }

  function syncLogoutBtn() {
    if (!els.logoutBtn) return;
    const show = Boolean(state.auth.enabled && state.auth.authenticated);
    els.logoutBtn.hidden = !show;
    if (show && state.auth.username) {
      els.logoutBtn.title = "退出当前账号（" + state.auth.username + "）并锁定面板";
    }
  }

  function resetPasswordInputMask(inputId) {
    const input = document.getElementById(inputId);
    if (input) input.type = "password";
    const eyeBtn = document.querySelector('[data-toggle-pw="' + inputId + '"]');
    if (eyeBtn) {
      eyeBtn.setAttribute("aria-pressed", "false");
      const eyeShow = eyeBtn.querySelector(".eye-show");
      const eyeHide = eyeBtn.querySelector(".eye-hide");
      if (eyeShow) eyeShow.hidden = false;
      if (eyeHide) eyeHide.hidden = true;
    }
  }

  function clearAuthCooldownTimer() {
    if (state.auth.cooldownTimer) {
      clearInterval(state.auth.cooldownTimer);
      state.auth.cooldownTimer = null;
    }
    if (els.loginSubmitBtn) els.loginSubmitBtn.disabled = false;
  }

  function showAuthPane(mode, opts) {
    if (els.authPaneSetup) els.authPaneSetup.hidden = mode !== "setup";
    if (els.authPaneLogin) els.authPaneLogin.hidden = mode !== "login";
    if (els.authPaneForgot) els.authPaneForgot.hidden = mode !== "forgot";
    if (els.setupError) els.setupError.hidden = true;
    if (els.loginError) els.loginError.hidden = true;
    if (els.forgotCheckMsg) els.forgotCheckMsg.hidden = true;
    resetPasswordInputMask("setupPassword");
    resetPasswordInputMask("loginPassword");

    if (mode === "setup") {
      clearAuthCooldownTimer();
      if (els.authSetupForm) els.authSetupForm.reset();
      if (els.setupUsername && !els.setupUsername.value) els.setupUsername.value = "admin";
      if (els.setupRemember) els.setupRemember.checked = true;
      const wasReset = Boolean(opts && opts.resetTriggered);
      if (els.setupResetPill) {
        els.setupResetPill.textContent = wasReset ? "密码已重置" : "首次部署";
        els.setupResetPill.className = "auth-pill-tag " + (wasReset ? "warn" : "brand");
      }
      updateSetupPwMeter("");
      setTimeout(() => {
        if (els.setupUsername && !els.setupUsername.value) els.setupUsername.focus();
        else if (els.setupPassword) els.setupPassword.focus();
      }, 60);
    } else if (mode === "login") {
      const savedUser = (els.loginUsername && els.loginUsername.value) || state.auth.username || "";
      if (els.authLoginForm) els.authLoginForm.reset();
      if (els.loginUsername && savedUser) els.loginUsername.value = savedUser;
      if (els.loginRemember) els.loginRemember.checked = true;
      setTimeout(() => {
        if (els.loginUsername && !els.loginUsername.value) els.loginUsername.focus();
        else if (els.loginPassword) els.loginPassword.focus();
      }, 60);
    }
  }

  function lockToAuthGate(mode, opts) {
    if (state.liveTimer) {
      clearInterval(state.liveTimer);
      state.liveTimer = null;
    }
    clearAuthCooldownTimer();
    clearLifespanCountdown();
    clearConsentCountdown();
    clearSmartRefreshTimers();
    state.writersReqSeq++;
    state.dailyIoReqSeq++;
    state.eventsReqSeq++;
    state.reportReqSeq++;
    state.healthReqSeq++;
    state.diskIoReqSeq++;
    state.systemReqSeq++;
    state.settingsReqSeq++;
    state.inFlight.health = false;
    state.inFlight.io = false;
    state.inFlight.system = false;
    if (state.historyAbort) {
      try { state.historyAbort.abort(); } catch (e) {}
      state.historyAbort = null;
    }
    if (state.reportAbort) {
      try { state.reportAbort.abort(); } catch (e) {}
      state.reportAbort = null;
    }
    state.reportData = null;
    state.writers = null;
    state.lastEvents = [];
    state.writersLastHtml = "";
    state.writersLastViewKey = "";
    state.writersLastStructKey = "";
    state.auth.audit_log = [];
    state.auth.editingMode = "";
    if (els.setAuthCurPw) els.setAuthCurPw.value = "";
    if (els.setAuthNewPw) els.setAuthNewPw.value = "";
    if (els.setAuthNewUser) els.setAuthNewUser.value = "";
    resetPasswordInputMask("setAuthCurPw");
    resetPasswordInputMask("setAuthNewPw");
    if (typeof syncAuthSettingsUi === "function") {
      try { syncAuthSettingsUi(true); } catch (e) {}
    }
    if (els.reportPosterCanvas) {
      const pCtx = els.reportPosterCanvas.getContext("2d");
      if (pCtx) pCtx.clearRect(0, 0, els.reportPosterCanvas.width, els.reportPosterCanvas.height);
    }
    if (els.reportMarkdownCode) els.reportMarkdownCode.textContent = "";
    if (els.authAuditList) els.authAuditList.innerHTML = "";
    if (els.writersListHost) els.writersListHost.innerHTML = "";
    if (els.themePanel) {
      if (typeof els.themePanel.hidePopover === "function") {
        try { els.themePanel.hidePopover(); } catch (e) {}
      }
      els.themePanel.classList.remove("open");
    }
    if (els.themeBtn) els.themeBtn.setAttribute("aria-expanded", "false");
    hideTooltip();
    if (els.cockpitTip) els.cockpitTip.hidden = true;
    if (els.connBanner) els.connBanner.hidden = true;
    [els.settingsModal, els.lifespanConfirmModal, els.reportModal, els.donateModal, els.consentModal].forEach((d) => {
      if (!d) return;
      if (d.open && typeof d.close === "function") {
        try { d.close(); } catch (e) {}
      } else if (d.hasAttribute && d.hasAttribute("open")) {
        d.removeAttribute("open");
      }
    });
    document.body.classList.remove("auth-checking");
    document.body.classList.add("auth-locked");
    if (els.authGate) els.authGate.hidden = false;
    syncLogoutBtn();
    updateAuthThemeBtnLabel();
    showAuthPane(mode, opts);
  }

  function unlockAndBootDashboard() {
    clearAuthCooldownTimer();
    document.body.classList.remove("auth-checking", "auth-locked");
    if (els.authGate) els.authGate.hidden = true;
    syncLogoutBtn();
    syncAuthSettingsUi(true);
    state.auth.bootedDashboard = true;
    if (!state.consentAccepted) {
      loadConsentStatus();
    }
    loadSettings().finally(() => {
      if (document.body.classList.contains("auth-locked") || document.body.classList.contains("auth-checking")) {
        return;
      }
      refreshAllNow(false);
      scheduleLiveLoop();
    });
  }

  function applyAuthStatusPayload(res) {
    if (!res) return;
    state.auth.initialized = Boolean(res.initialized);
    state.auth.enabled = Boolean(res.enabled);
    state.auth.has_password = Boolean(res.has_password);
    state.auth.authenticated = Boolean(res.authenticated);
    if (typeof res.username === "string") {
      state.auth.username = res.username;
    }
    if (Array.isArray(res.audit_log)) {
      state.auth.audit_log = res.audit_log;
    }
    if (typeof res.recent_fail_24h === "number") {
      state.auth.recent_fail_24h = res.recent_fail_24h;
    }
    if (typeof res.client_is_local === "boolean") {
      state.auth.client_is_local = res.client_is_local;
    }
    if (res.version) {
      updateAuthVerBadge(res.version);
    }
    syncLogoutBtn();
  }

  function generateStrongPassword() {
    const upper = "ABCDEFGHJKLMNPQRSTUVWXYZ";
    const lower = "abcdefghjkmnpqrstuvwxyz";
    const digits = "23456789";
    const pool = upper + lower + digits;
    const randIdx = (max) => {
      if (window.crypto && window.crypto.getRandomValues) {
        const arr = new Uint32Array(1);
        window.crypto.getRandomValues(arr);
        return arr[0] % max;
      }
      return Math.floor(Math.random() * max);
    };
    const pick = (s) => s.charAt(randIdx(s.length));
    const seg = () => pick(upper) + pick(lower) + pick(digits) + pick(pool);
    return seg() + "-" + seg() + "-" + seg();
  }

  const COMMON_WEAK_PWS = new Set([
    "12345678", "123456789", "1234567890", "87654321",
    "88888888", "66666666", "00000000", "11111111", "12341234",
    "abc12345", "abc123456", "a1234567", "a12345678",
    "admin123", "admin1234", "admin12345", "admin888", "admin2025", "admin2026",
    "root1234", "root123456", "password", "password1", "password123",
    "pass1234", "pass123456", "qwerty12", "qwerty123", "qwe12345", "qwe123456",
    "nas12345", "nas123456", "zspace123", "zspace2026", "nasvital123",
    "iloveyou", "welcome1",
  ]);
  const WEAK_SEQUENCES = [
    "01234", "12345", "23456", "34567", "45678", "56789",
    "98765", "87654", "76543", "65432", "54321", "43210",
    "abcde", "bcdef", "qwert", "asdfg", "zxcvb",
  ];

  function checkClientPassword(username, pw) {
    if (!pw || pw.length < 8) {
      return "密码至少需要 8 位，且包含字母和数字（不强制特殊符号）。";
    }
    if (pw.length > 128) {
      return "密码长度不能超过 128 位。";
    }
    const lower = pw.trim().toLowerCase();
    const uLower = (username || "").trim().toLowerCase();
    if (uLower && (lower === uLower || (uLower.length >= 3 && lower.includes(uLower)))) {
      return "密码不能与用户名相同或包含用户名，请换一个更专属的组合。";
    }
    if (COMMON_WEAK_PWS.has(lower)) {
      return "该密码属于高频弱口令，反代公网容易被猜中，请换一个更专属的组合。";
    }
    if (pw.length < 12 && WEAK_SEQUENCES.some((s) => lower.includes(s))) {
      return "请避免使用 12345 / qwert 等连续简单序列，可点「随机强密码」一键生成。";
    }
    if (new Set(Array.from(pw)).size < 4) {
      return "重复字符过多，请增加不同字符组合以提升安全性。";
    }
    const hasLetter = /[A-Za-z\u4e00-\u9fff]/.test(pw);
    const hasDigit = /\d/.test(pw);
    const hasSymbol = /[^A-Za-z0-9\u4e00-\u9fff]/.test(pw);
    const kinds = (hasLetter ? 1 : 0) + (hasDigit ? 1 : 0) + (hasSymbol ? 1 : 0);
    if (kinds < 2) {
      return "请至少包含字母和数字（无需强制特殊符号）。";
    }
    return "";
  }

  function updateSetupPwMeter(val) {
    if (!els.setupPwMeter || !els.setupPwMeterText) return;
    const len = val ? val.length : 0;
    const u = (els.setupUsername && els.setupUsername.value) || "";
    if (len === 0) {
      els.setupPwMeter.removeAttribute("data-level");
      els.setupPwMeterText.textContent = "8 位+ · 字母+数字";
      return;
    }
    const err = checkClientPassword(u, val);
    if (err) {
      els.setupPwMeter.setAttribute("data-level", "1");
      if (len < 8) els.setupPwMeterText.textContent = "还差 " + (8 - len) + " 位";
      else if (err.includes("用户名")) els.setupPwMeterText.textContent = "勿包含用户名";
      else if (err.includes("弱口令") || err.includes("连续")) els.setupPwMeterText.textContent = "弱口令请更换";
      else els.setupPwMeterText.textContent = "需含字母+数字";
      return;
    }
    const hasMix3 = /[A-Z]/.test(val) && /[a-z]/.test(val) && /\d/.test(val);
    if (len >= 12 || (len >= 10 && hasMix3)) {
      els.setupPwMeter.setAttribute("data-level", "3");
      els.setupPwMeterText.textContent = "强密码推荐";
    } else if (len >= 10 || hasMix3) {
      els.setupPwMeter.setAttribute("data-level", "2");
      els.setupPwMeterText.textContent = "稳妥可靠";
    } else {
      els.setupPwMeter.setAttribute("data-level", "2");
      els.setupPwMeterText.textContent = "达标可用";
    }
  }

  function setLoginCooldown(sec) {
    if (state.auth.cooldownTimer) {
      clearInterval(state.auth.cooldownTimer);
      state.auth.cooldownTimer = null;
    }
    let remain = Math.max(1, Math.round(sec || 60));
    const renderTick = () => {
      if (els.loginError) {
        els.loginError.textContent = "密码连续输错次数过多，已临时锁定 " + remain + " 秒以防暴力破解";
        els.loginError.hidden = false;
      }
      if (els.loginSubmitBtn) els.loginSubmitBtn.disabled = true;
    };
    renderTick();
    state.auth.cooldownTimer = setInterval(() => {
      remain -= 1;
      if (remain <= 0) {
        clearInterval(state.auth.cooldownTimer);
        state.auth.cooldownTimer = null;
        if (els.loginSubmitBtn) els.loginSubmitBtn.disabled = false;
        if (els.loginError) {
          els.loginError.textContent = "冷却已结束，可重新尝试登录";
        }
      } else {
        renderTick();
      }
    }, 1000);
  }

  function renderAuthAuditLog() {
    if (!els.authAuditBox || !els.authAuditList) return;
    const logs = Array.isArray(state.auth.audit_log) ? state.auth.audit_log : [];
    if (!logs.length) {
      els.authAuditBox.hidden = true;
      return;
    }
    els.authAuditBox.hidden = false;
    const fail24 = Number(state.auth.recent_fail_24h) || 0;
    if (els.authAuditSummary) {
      els.authAuditSummary.textContent = fail24 > 0
        ? "近 24h 拦截异常尝试 " + fail24 + " 次"
        : "近 24h 无异常撞库拦截";
      els.authAuditSummary.className = "auth-audit-summary" + (fail24 > 0 ? " warn" : "");
    }
    const labelMap = {
      login_ok: "登录成功",
      login_fail: "密码错误",
      login_locked: "触发锁定",
      setup: "初始配置",
      config_change: "安全变更",
      revoke_all: "全端下线",
      reset: "密码重置",
    };
    const fmtT = (iso) => {
      if (!iso) return "";
      const d = new Date(iso);
      if (Number.isNaN(d.getTime())) return "";
      const p = (n) => (n < 10 ? "0" + n : String(n));
      return p(d.getMonth() + 1) + "-" + p(d.getDate()) + " " + p(d.getHours()) + ":" + p(d.getMinutes());
    };
    els.authAuditList.innerHTML = logs.slice(0, 5).map((ev) => {
      const ok = Boolean(ev.ok);
      const tag = labelMap[ev.action] || (ok ? "安全操作" : "拦截");
      const desc = ev.agent || ev.detail || "本地操作";
      const meta = [ev.ip || "", fmtT(ev.time)].filter(Boolean).join(" · ");
      return (
        '<li class="auth-audit-item">' +
          '<span class="auth-audit-left">' +
            '<span class="auth-audit-tag ' + (ok ? "ok" : "fail") + '">' + escapeHtml(tag) + "</span>" +
            '<span class="auth-audit-desc" title="' + escapeHtml((ev.agent ? ev.agent + " · " : "") + (ev.detail || "")) + '">' + escapeHtml(desc) + "</span>" +
          "</span>" +
          '<span class="auth-audit-meta">' + escapeHtml(meta) + "</span>" +
        "</li>"
      );
    }).join("");
  }

  function syncAuthSettingsUi(resetDrawer) {
    const enabled = Boolean(state.auth.enabled);
    const user = state.auth.username || "";

    if (els.authSettingStatePill) {
      els.authSettingStatePill.textContent = enabled ? "已开启" : "未开启";
      els.authSettingStatePill.className = "mini-pill" + (enabled ? " ok" : "");
    }
    if (els.setAuthEnabled && resetDrawer) {
      els.setAuthEnabled.checked = enabled;
    }
    if (els.authSettingToolbar) {
      els.authSettingToolbar.hidden = !enabled;
    }
    if (els.authSettingUserMeta) {
      els.authSettingUserMeta.textContent = user || "—";
    }
    renderAuthAuditLog();
    if (resetDrawer) {
      state.auth.editingMode = "";
      if (els.authSettingDrawer) els.authSettingDrawer.hidden = true;
      if (els.authEditCredsBtn) els.authEditCredsBtn.setAttribute("aria-expanded", "false");
      if (els.setAuthCurPw) els.setAuthCurPw.value = "";
      if (els.setAuthNewPw) els.setAuthNewPw.value = "";
      resetPasswordInputMask("setAuthCurPw");
      resetPasswordInputMask("setAuthNewPw");
      if (els.setAuthNewUser) els.setAuthNewUser.value = user || "admin";
      if (els.authConfigStatus) {
        els.authConfigStatus.textContent = "";
        els.authConfigStatus.className = "settings-status";
      }
    }
  }

  function openAuthSettingsDrawer(mode) {
    state.auth.editingMode = mode;
    if (els.authSettingDrawer) els.authSettingDrawer.hidden = false;
    if (els.authEditCredsBtn) {
      els.authEditCredsBtn.setAttribute("aria-expanded", mode === "creds" ? "true" : "false");
    }
    if (els.authConfigStatus) {
      els.authConfigStatus.textContent = "";
      els.authConfigStatus.className = "settings-status";
    }
    if (els.setAuthCurPw) els.setAuthCurPw.value = "";
    if (els.setAuthNewPw) els.setAuthNewPw.value = "";
    resetPasswordInputMask("setAuthCurPw");
    resetPasswordInputMask("setAuthNewPw");
    if (els.setAuthNewUser) els.setAuthNewUser.value = state.auth.username || "admin";

    if (mode === "enable") {
      if (els.authCurPwRow) els.authCurPwRow.hidden = true;
      if (els.authNewCredsRow) els.authNewCredsRow.hidden = false;
      if (els.authDrawerNote) {
        els.authDrawerNote.className = "auth-drawer-note";
        els.authDrawerNote.textContent = state.auth.has_password
          ? "检测到已有保存账号（" + (state.auth.username || "admin") + "），可直接点下方「开启密码保护」重新开启，或留空密码沿用原密码。"
          : "请设置登录用户名和至少 8 位密码（含字母与数字，勿含用户名），开启后反代公网访问将自动受密码保护。";
      }
      if (els.setAuthNewPw) {
        els.setAuthNewPw.placeholder = state.auth.has_password ? "留空沿用原密码" : "8 位以上，含字母与数字";
      }
      if (els.authSaveBtn) els.authSaveBtn.textContent = "开启密码保护";
    } else if (mode === "disable") {
      if (els.authCurPwRow) els.authCurPwRow.hidden = false;
      if (els.authNewCredsRow) els.authNewCredsRow.hidden = true;
      if (els.authDrawerNote) {
        const host = (window.location && window.location.hostname) || "";
        const isPublicHost = Boolean(host && !/^(localhost|127\.|10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7])\.|\[::1\])/.test(host));
        const remoteRisk = !state.auth.client_is_local || isPublicHost;
        els.authDrawerNote.className = "auth-drawer-note warn";
        els.authDrawerNote.textContent = remoteRisk
          ? "高风险提醒：检测到当前正通过公网 IP 或域名反代访问，强烈不建议关闭密码防护！如确需关闭，请输入当前密码确认："
          : "关闭后，任何能访问该端口的人都将直接看到面板数据（如已配置公网反代请勿关闭）。请输入当前密码确认：";
      }
      if (els.authSaveBtn) els.authSaveBtn.textContent = "确认关闭保护";
      if (els.setAuthCurPw) setTimeout(() => els.setAuthCurPw.focus(), 40);
    } else if (mode === "creds") {
      if (els.authCurPwRow) els.authCurPwRow.hidden = !state.auth.enabled;
      if (els.authNewCredsRow) els.authNewCredsRow.hidden = false;
      if (els.authDrawerNote) {
        els.authDrawerNote.className = "auth-drawer-note";
        els.authDrawerNote.textContent = "验证当前密码后可修改用户名或新密码（新密码留空则仅修改用户名，修改后其他设备需重新登录）。";
      }
      if (els.setAuthNewPw) els.setAuthNewPw.placeholder = "留空表示不改密码";
      if (els.authSaveBtn) els.authSaveBtn.textContent = "更新账号密码";
      if (els.setAuthCurPw && state.auth.enabled) setTimeout(() => els.setAuthCurPw.focus(), 40);
    }
  }

  function initAuthFlow() {
    onUnauthorizedApi = (needsSetup, resetTriggered) => {
      if (state.liveTimer) {
        clearInterval(state.liveTimer);
        state.liveTimer = null;
      }
      state.auth.authenticated = false;
      if (needsSetup) {
        state.auth.initialized = false;
        state.auth.enabled = false;
      }
      if (!document.body.classList.contains("auth-locked")) {
        lockToAuthGate(needsSetup ? "setup" : "login", { resetTriggered });
      }
    };

    // 全局密码显示/隐藏切换按钮（覆盖初始化、登录、设置页）
    document.addEventListener("click", (e) => {
      const btn = e.target && e.target.closest ? e.target.closest("[data-toggle-pw]") : null;
      if (!btn) return;
      const targetId = btn.getAttribute("data-toggle-pw");
      const input = targetId ? document.getElementById(targetId) : null;
      if (!input) return;
      const show = input.type === "password";
      input.type = show ? "text" : "password";
      btn.setAttribute("aria-pressed", String(show));
      const eyeShow = btn.querySelector(".eye-show");
      const eyeHide = btn.querySelector(".eye-hide");
      if (eyeShow) eyeShow.hidden = show;
      if (eyeHide) eyeHide.hidden = !show;
      input.focus();
    });

    // 全局「随机强密码」生成按钮（生成后自动显示明文方便保存/复制）
    document.addEventListener("click", (e) => {
      const btn = e.target && e.target.closest ? e.target.closest("[data-gen-pw]") : null;
      if (!btn) return;
      const targetId = btn.getAttribute("data-gen-pw");
      const input = targetId ? document.getElementById(targetId) : null;
      if (!input) return;
      const pw = generateStrongPassword();
      input.value = pw;
      input.type = "text";
      const eyeBtn = document.querySelector('[data-toggle-pw="' + targetId + '"]');
      if (eyeBtn) {
        eyeBtn.setAttribute("aria-pressed", "true");
        const eyeShow = eyeBtn.querySelector(".eye-show");
        const eyeHide = eyeBtn.querySelector(".eye-hide");
        if (eyeShow) eyeShow.hidden = true;
        if (eyeHide) eyeHide.hidden = false;
      }
      if (targetId === "setupPassword") {
        updateSetupPwMeter(pw);
        if (els.setupError) els.setupError.hidden = true;
      } else if (targetId === "setAuthNewPw" && els.authConfigStatus) {
        els.authConfigStatus.textContent = "";
      }
      input.focus();
      input.select();
    });

    // 暂停/恢复登录页动效（WCAG 2.2.2）
    if (els.authMotionToggleBtn && els.authGate) {
      els.authMotionToggleBtn.addEventListener("click", () => {
        const paused = els.authGate.classList.toggle("motion-paused");
        els.authMotionToggleBtn.setAttribute("aria-pressed", String(paused));
        els.authMotionToggleBtn.setAttribute("aria-label", paused ? "恢复背景演示动效" : "暂停背景演示动效");
        const pauseIcon = els.authMotionToggleBtn.querySelector(".icon-pause");
        const playIcon = els.authMotionToggleBtn.querySelector(".icon-play");
        if (pauseIcon) pauseIcon.hidden = paused;
        if (playIcon) playIcon.hidden = !paused;
        if (els.authMotionToggleText) {
          els.authMotionToggleText.textContent = paused ? "恢复动效" : "暂停动效";
        }
      });
    }

    // 登录页快速切换深浅外观
    if (els.authThemeToggleBtn) {
      els.authThemeToggleBtn.addEventListener("click", () => {
        const curMode = document.documentElement.getAttribute("data-mode");
        const t = getTheme();
        t.modePref = curMode === "dark" ? "light" : "dark";
        applyTheme(t);
        updateAuthThemeBtnLabel();
      });
    }

    if (els.setupUsername) {
      els.setupUsername.addEventListener("input", () => {
        if (els.setupPassword && els.setupPassword.value) updateSetupPwMeter(els.setupPassword.value);
      });
    }
    if (els.setupPassword) {
      els.setupPassword.addEventListener("input", () => {
        updateSetupPwMeter(els.setupPassword.value);
        if (els.setupError) els.setupError.hidden = true;
      });
    }

    // 1. 首次部署账号创建表单
    if (els.authSetupForm) {
      els.authSetupForm.addEventListener("submit", (e) => {
        e.preventDefault();
        const username = (els.setupUsername && els.setupUsername.value || "").trim();
        const password = (els.setupPassword && els.setupPassword.value) || "";
        const remember = els.setupRemember ? els.setupRemember.checked : true;

        if (!username) {
          if (els.setupError) {
            els.setupError.textContent = "请输入一个易记的用户名（例如 admin）。";
            els.setupError.hidden = false;
          }
          shakeAuthCard();
          if (els.setupUsername) els.setupUsername.focus();
          return;
        }
        const pwErr = checkClientPassword(username, password);
        if (pwErr) {
          if (els.setupError) {
            els.setupError.textContent = pwErr;
            els.setupError.hidden = false;
          }
          shakeAuthCard();
          if (els.setupPassword) els.setupPassword.focus();
          return;
        }

        if (els.setupSubmitBtn) els.setupSubmitBtn.disabled = true;
        if (els.setupError) els.setupError.hidden = true;

        nativeFetch("/api/auth/setup", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ username, password, skip: false, remember }),
        })
          .then((r) => r.json().then((body) => ({ ok: r.ok, status: r.status, body })))
          .then(({ ok, body }) => {
            if (!ok) throw new Error((body && body.error) || "初始化失败");
            applyAuthStatusPayload(body);
            if (els.setupPassword) els.setupPassword.value = "";
            unlockAndBootDashboard();
          })
          .catch((err) => {
            if (els.setupError) {
              els.setupError.textContent = err.message || "账号初始化失败，请重试";
              els.setupError.hidden = false;
            }
            shakeAuthCard();
          })
          .finally(() => {
            if (els.setupSubmitBtn) els.setupSubmitBtn.disabled = false;
          });
      });
    }

    // 2. 密码登录表单
    if (els.authLoginForm) {
      els.authLoginForm.addEventListener("submit", (e) => {
        e.preventDefault();
        const username = (els.loginUsername && els.loginUsername.value || "").trim();
        const password = (els.loginPassword && els.loginPassword.value) || "";
        const remember = els.loginRemember ? els.loginRemember.checked : true;

        if (!username || !password) {
          if (els.loginError) {
            els.loginError.textContent = "请输入用户名和登录密码。";
            els.loginError.hidden = false;
          }
          shakeAuthCard();
          if (!username && els.loginUsername) els.loginUsername.focus();
          else if (els.loginPassword) els.loginPassword.focus();
          return;
        }

        if (els.loginSubmitBtn) els.loginSubmitBtn.disabled = true;
        if (els.loginError) els.loginError.hidden = true;

        nativeFetch("/api/auth/login", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ username, password, remember }),
        })
          .then((r) => r.json().then((body) => ({ ok: r.ok, status: r.status, body })))
          .then(({ ok, status, body }) => {
            if (!ok) {
              if (status === 409 && body && body.needs_setup) {
                state.auth.initialized = false;
                state.auth.enabled = false;
                showAuthPane("setup", { resetTriggered: true });
                return;
              }
              if (status === 429 && body && body.retry_after) {
                setLoginCooldown(body.retry_after);
                shakeAuthCard();
                return;
              }
              let msg = (body && body.error) || "用户名或密码不正确";
              if (body && typeof body.remain_attempts === "number" && body.remain_attempts > 0) {
                msg += "（还可尝试 " + body.remain_attempts + " 次）";
              }
              if (els.loginError) {
                els.loginError.textContent = msg;
                els.loginError.hidden = false;
              }
              shakeAuthCard();
              if (els.loginPassword) {
                els.loginPassword.select();
                els.loginPassword.focus();
              }
              return;
            }
            if (state.auth.cooldownTimer) {
              clearInterval(state.auth.cooldownTimer);
              state.auth.cooldownTimer = null;
            }
            applyAuthStatusPayload(body);
            if (els.loginPassword) els.loginPassword.value = "";
            unlockAndBootDashboard();
          })
          .catch((err) => {
            if (els.loginError) {
              els.loginError.textContent = "网络请求失败：" + (err.message || "请检查连接");
              els.loginError.hidden = false;
            }
            shakeAuthCard();
          })
          .finally(() => {
            if (!state.auth.cooldownTimer && els.loginSubmitBtn) {
              els.loginSubmitBtn.disabled = false;
            }
          });
      });
    }

    // 3. 忘记密码切换 & 实时检测重置哨兵文件
    if (els.authGoForgotBtn) {
      els.authGoForgotBtn.addEventListener("click", () => showAuthPane("forgot"));
    }
    if (els.authBackLoginBtn) {
      els.authBackLoginBtn.addEventListener("click", () => showAuthPane("login"));
    }
    if (els.forgotCheckBtn) {
      els.forgotCheckBtn.addEventListener("click", () => {
        els.forgotCheckBtn.disabled = true;
        nativeFetch("/api/auth/status", { cache: "no-store" })
          .then((r) => r.json())
          .then((res) => {
            applyAuthStatusPayload(res);
            if (!res.initialized) {
              showAuthPane("setup", { resetTriggered: true });
            } else if (!res.enabled) {
              unlockAndBootDashboard();
            } else if (els.forgotCheckMsg) {
              els.forgotCheckMsg.textContent = "暂未检测到重置操作：请确认已在映射的 NasVital/data 目录内新建空文件或空文件夹 RESET_PASSWORD（或删除 auth.json）后再点此检测。";
              els.forgotCheckMsg.hidden = false;
            }
          })
          .catch(() => {
            if (els.forgotCheckMsg) {
              els.forgotCheckMsg.textContent = "检测请求失败，请确认容器运行正常后重试。";
              els.forgotCheckMsg.hidden = false;
            }
          })
          .finally(() => {
            els.forgotCheckBtn.disabled = false;
          });
      });
    }

    // 4. 顶栏退出登录按钮
    if (els.logoutBtn) {
      els.logoutBtn.addEventListener("click", () => {
        els.logoutBtn.disabled = true;
        nativeFetch("/api/auth/logout", { method: "POST" })
          .catch(() => {})
          .finally(() => {
            els.logoutBtn.disabled = false;
            state.auth.authenticated = false;
            if (els.loginUsername && state.auth.username) {
              els.loginUsername.value = state.auth.username;
            }
            lockToAuthGate("login");
          });
      });
    }

    // 5. 设置页：开启/关闭密码登录防护 & 修改用户名/密码
    if (els.setAuthEnabled) {
      els.setAuthEnabled.addEventListener("change", () => {
        const wantOn = els.setAuthEnabled.checked;
        if (wantOn === state.auth.enabled) {
          syncAuthSettingsUi(true);
          return;
        }
        openAuthSettingsDrawer(wantOn ? "enable" : "disable");
      });
    }
    if (els.authEditCredsBtn) {
      els.authEditCredsBtn.addEventListener("click", () => {
        if (state.auth.editingMode === "creds") {
          syncAuthSettingsUi(true);
        } else {
          openAuthSettingsDrawer("creds");
        }
      });
    }
    if (els.authRevokeAllBtn) {
      els.authRevokeAllBtn.addEventListener("click", () => {
        els.authRevokeAllBtn.disabled = true;
        fetch("/api/auth/revoke-all", { method: "POST" })
          .then((r) => r.json().then((body) => ({ ok: r.ok, body })))
          .then(({ ok, body }) => {
            if (!ok) throw new Error((body && body.error) || "下线其他设备失败");
            applyAuthStatusPayload(body);
            syncAuthSettingsUi(false);
            if (els.settingsStatus) {
              els.settingsStatus.textContent = "✓ 已重置会话密钥，其他全部已登录设备已强制下线";
              els.settingsStatus.className = "settings-status";
            }
          })
          .catch((err) => {
            if (els.settingsStatus) {
              els.settingsStatus.textContent = "下线失败：" + (err.message || "请重试");
              els.settingsStatus.className = "settings-status err";
            }
          })
          .finally(() => {
            els.authRevokeAllBtn.disabled = false;
          });
      });
    }
    if (els.authCancelEditBtn) {
      els.authCancelEditBtn.addEventListener("click", () => syncAuthSettingsUi(true));
    }
    if (els.authSettingDrawer) {
      els.authSettingDrawer.addEventListener("keydown", (e) => {
        if (e.key === "Enter" && e.target && e.target.tagName === "INPUT") {
          e.preventDefault();
          if (els.authSaveBtn && !els.authSaveBtn.disabled) els.authSaveBtn.click();
        }
      });
    }
    if (els.authSaveBtn) {
      els.authSaveBtn.addEventListener("click", () => {
        const mode = state.auth.editingMode;
        if (!mode) return;
        const curPw = (els.setAuthCurPw && els.setAuthCurPw.value) || "";
        const newUser = (els.setAuthNewUser && els.setAuthNewUser.value || "").trim();
        const newPw = (els.setAuthNewPw && els.setAuthNewPw.value) || "";
        const setErr = (msg) => {
          if (els.authConfigStatus) {
            els.authConfigStatus.textContent = msg;
            els.authConfigStatus.className = "settings-status err";
          }
        };

        let payload = null;
        if (mode === "disable") {
          if (!curPw) { setErr("请输入当前密码以确认关闭防护"); return; }
          payload = { enabled: false, current_password: curPw };
        } else if (mode === "enable") {
          if (!state.auth.has_password) {
            if (!newUser) { setErr("请填写登录用户名"); return; }
            const pwErr = checkClientPassword(newUser, newPw);
            if (pwErr) { setErr(pwErr); return; }
          } else if (newPw) {
            const pwErr = checkClientPassword(newUser || state.auth.username, newPw);
            if (pwErr) { setErr(pwErr); return; }
          }
          payload = { enabled: true, new_username: newUser, new_password: newPw };
        } else if (mode === "creds") {
          if (state.auth.enabled && !curPw) { setErr("请输入当前密码验证身份"); return; }
          if (!newUser) { setErr("用户名不能为空"); return; }
          if (newPw) {
            const pwErr = checkClientPassword(newUser, newPw);
            if (pwErr) { setErr(pwErr); return; }
          }
          if (newUser === state.auth.username && !newPw) { setErr("用户名与密码均未改动"); return; }
          payload = { enabled: true, current_password: curPw, new_username: newUser, new_password: newPw };
        }

        els.authSaveBtn.disabled = true;
        fetch("/api/auth/config", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(payload),
        })
          .then((r) => r.json().then((body) => ({ ok: r.ok, body })))
          .then(({ ok, body }) => {
            if (!ok) throw new Error((body && body.error) || "保存安全设置失败");
            applyAuthStatusPayload(body);
            syncAuthSettingsUi(true);
            if (els.settingsStatus) {
              els.settingsStatus.textContent = mode === "disable"
                ? "✓ 已关闭密码登录访问防护"
                : (mode === "creds" ? "✓ 登录账号与密码已更新并刷新会话" : "✓ 已开启密码登录访问防护");
              els.settingsStatus.className = "settings-status";
            }
          })
          .catch((err) => setErr(err.message || "保存失败"))
          .finally(() => {
            els.authSaveBtn.disabled = false;
          });
      });
    }
  }

  function bootAuthAndDashboard() {
    nativeFetch("/api/auth/status", { cache: "no-store" })
      .then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); })
      .then((res) => {
        applyAuthStatusPayload(res);
        if (!res.initialized) {
          lockToAuthGate("setup", { resetTriggered: Boolean(res.reset_triggered) });
        } else if (res.enabled && !res.authenticated) {
          lockToAuthGate("login");
        } else {
          unlockAndBootDashboard();
        }
      })
      .catch(() => {
        // 若 /api/auth/status 异常（例如极端老代理缓存），回退放行并在顶部展示连接异常
        unlockAndBootDashboard();
      });
  }

  nativeFetch("/api/version", { cache: "no-store" })
    .then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); })
    .then((v) => {
      const ver = v.version || "dev";
      if (els.verText) els.verText.textContent = ver;
      if (els.headerVerBadge) {
        els.headerVerBadge.textContent = /^v/i.test(ver) ? ver : "v" + ver;
      }
      updateAuthVerBadge(ver);
    })
    .catch(() => {});

  initTheme();
  initSectionNav();
  initCockpitTooltips();
  initDonate();
  initConsentFlow();
  initSettingsModal();
  initReportModal();
  initLiveControls();
  initAuthFlow();
  bootAuthAndDashboard();

  document.addEventListener("visibilitychange", () => {
    if (!document.hidden && state.liveEnabled && state.auth.bootedDashboard && !document.body.classList.contains("auth-locked")) {
      refreshAllNow(false);
    }
  });
})();
