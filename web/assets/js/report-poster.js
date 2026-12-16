// NasVital 脱敏体检报告生成器（Markdown + JSON + 手机长图海报 PNG Canvas 渲染引擎）
(function (global) {
  "use strict";

  const LEVEL_TEXT = {
    ok: "状态正常",
    warn: "需要关注",
    crit: "高危告警",
    unknown: "数据不足",
  };

  const FONT_SANS = '-apple-system, BlinkMacSystemFont, "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", "Segoe UI", sans-serif';
  const FONT_MONO = '"SF Mono", ui-monospace, Menlo, Consolas, monospace';

  function fmtBytesHuman(bytes) {
    if (bytes == null || Number.isNaN(bytes) || bytes < 0) return "—";
    if (bytes === 0) return "0 B";
    if (bytes >= 1e12) return (bytes / 1e12).toFixed(2).replace(/\.00$/, "") + " TB";
    if (bytes >= 1e9) return (bytes / 1e9).toFixed(2).replace(/\.00$/, "") + " GB";
    if (bytes >= 1e6) return (bytes / 1e6).toFixed(1).replace(/\.0$/, "") + " MB";
    if (bytes >= 1e3) return (bytes / 1e3).toFixed(1).replace(/\.0$/, "") + " KB";
    return Math.round(bytes) + " B";
  }

  function fmtBpsHuman(bps) {
    if (bps == null || Number.isNaN(bps) || bps < 0) return "—";
    if (bps === 0) return "0 B/s";
    if (bps >= 1e9) return (bps / 1e9).toFixed(2) + " GB/s";
    if (bps >= 1e6) return (bps / 1e6).toFixed(2) + " MB/s";
    if (bps >= 1e3) return (bps / 1e3).toFixed(1) + " KB/s";
    return Math.round(bps) + " B/s";
  }

  function fmtDaysHuman(days) {
    if (days == null || Number.isNaN(days)) return "—";
    if (days <= 0) return "0 天";
    if (days < 1) return "约 " + Math.max(1, Math.round(days * 24)) + " 小时";
    if (days < 45) return "约 " + Math.round(days) + " 天";
    if (days < 365) return "约 " + (days / 30.4375).toFixed(1) + " 个月";
    if (days <= 36500) return "约 " + (days / 365.25).toFixed(1) + " 年";
    return "> 100 年";
  }

  function fmtHoursAge(hours) {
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

  function diskTemperatureLabel(disk, includeSampleTime) {
    if (!Number.isFinite(disk.temp_c)) return "—";
    const isHwmon = disk.temp_source === "hwmon";
    const source = isHwmon ? "hwmon" : "SMART";
    const time = includeSampleTime ? fmtDateShort(disk.temp_sampled_at) : "";
    return disk.temp_c.toFixed(isHwmon ? 1 : 0) + " °C（" + [source, time].filter(Boolean).join(" · ") + "）";
  }

  function diskErrorLabel(disk) {
    if (disk.kind === "NVMe SSD") return "媒体错误 " + (disk.media_errors ?? "—");
    const count = [disk.reallocated_sector_ct, disk.pending_sector_ct, disk.uncorrectable_sector_ct]
      .map((n) => n ?? "—").join("/");
    const delta = (disk.reallocated_delta_7d || 0) + (disk.pending_delta_7d || 0) + (disk.uncorrectable_delta_7d || 0);
    return "坏扇区 05/C5/C6 " + count + (delta > 0 ? "（近 7 天 +" + delta + "）" : "");
  }

  function fanPWMSummary(fans) {
    const activeFans = fans.filter((f) => f && Number(f.rpm) > 0);
    const pwmFans = activeFans.filter((f) => f.has_pwm && f.pwm_enable !== 0);
    const disabled = activeFans.filter((f) => f.pwm_enable === 0).length;
    const pwm = pwmFans.length ? " · PWM " + Math.max(...pwmFans.map((f) => Math.round(f.pwm_percent ?? 0))) + "%" : "";
    return pwm + (disabled ? " · " + disabled + " 路调速关闭" : "");
  }

  function fmtVersionTag(v) {
    const s = String(v || "0.4.3").trim();
    return /^v/i.test(s) ? s : "v" + s;
  }

  function fmtUptimeShort(sec) {
    if (!sec || sec <= 0) return "—";
    const d = Math.floor(sec / 86400);
    const h = Math.floor((sec % 86400) / 3600);
    if (d > 0) return d + " 天 " + h + " 小时";
    const m = Math.floor((sec % 3600) / 60);
    return h > 0 ? h + " 小时 " + m + " 分" : m + " 分钟";
  }

  function fmtDateShort(iso) {
    if (!iso) return "";
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return String(iso);
    const p = (n) => (n < 10 ? "0" + n : String(n));
    return d.getFullYear() + "-" + p(d.getMonth() + 1) + "-" + p(d.getDate()) + " " + p(d.getHours()) + ":" + p(d.getMinutes());
  }

  function isSmartSysDev(dev) {
    return Boolean(dev && dev.kind && dev.kind !== "emmc");
  }

  function isExt4EstDev(dev) {
    if (!dev) return false;
    if (dev.health_source) return dev.health_source === "ext4_lifetime";
    return Boolean(isSmartSysDev(dev) && !dev.smart_available && Number(dev.ext4_total_written_bytes) > 0);
  }

  function isExt4BreakerDev(dev) {
    if (!isExt4EstDev(dev)) return false;
    return String(dev.level_label || "").includes("熔断") || String(dev.headline || "").includes("熔断");
  }

  function validWorstLifeTime(a, b) {
    const va = Number(a);
    const vb = Number(b);
    let w = 0;
    if (va >= 1 && va <= 11 && va > w) w = va;
    if (vb >= 1 && vb <= 11 && vb > w) w = vb;
    return w;
  }

  function isThermalOnlyCritDev(dev, isSmart, isExt4Est) {
    if (!dev || !isSmart || isExt4Est) return false;
    if ((dev.critical_warning || 0) > 0 || (dev.media_errors || 0) > 0) return false;
    if (dev.available_spare != null && Number(dev.available_spare) <= 10) return false;
    const lbl = String(dev.level_label || "");
    const hl = String(dev.headline || "");
    return lbl.includes("过热") || hl.includes("温度过高");
  }

  function fmtTierSafe(v) {
    const n = Number(v);
    if (!Number.isFinite(n) || n <= 0) return "—";
    if (n === 11) return "超标称(11)";
    if (n > 11) return "保留值(0x" + n.toString(16).padStart(2, "0") + ")";
    return "第 " + n + " 档";
  }

  function fmtEolHexSafe(v) {
    const n = Number(v);
    if (!Number.isFinite(n) || n <= 0) return "未上报";
    return "0x" + n.toString(16).padStart(2, "0");
  }

  function isSsdLifespanEstSummary(d) {
    if (!d) return false;
    return Boolean((d.est_remain_days != null && Number(d.est_remain_days) > 0) || /预计还可服役|推算时长/.test(d.lifespan_summary || ""));
  }

  function computePrimaryEMMCStats(report) {
    const showEst = Boolean(report && report.show_lifespan_estimate);
    const list = report.emmc || [];
    if (!list.length) return null;
    const rank = { unknown: 0, ok: 1, warn: 2, crit: 3 };
    let primary = list[0];
    if (report.daily_io && report.daily_io.device) {
      const matched = list.find((d) => d.name === report.daily_io.device);
      if (matched) primary = matched;
    } else {
      list.forEach((d) => {
        if ((rank[d.level] || 0) > (rank[primary.level] || 0)) primary = d;
      });
    }

    const isSmart = isSmartSysDev(primary);
    const isExt4Est = isExt4EstDev(primary);
    const isExt4Breaker = isExt4BreakerDev(primary);
    const worstTyp = isSmart ? -1 : validWorstLifeTime(primary.life_time_typ_a, primary.life_time_typ_b);
    const factor = report.endurance_factor || 1000;
    const sizeBytes = Number(primary.size_bytes) || 0;
    const ext4Written = Number(primary.ext4_total_written_bytes) || 0;
    const ext4AgeDays = Number(primary.ext4_age_days) || 0;
    const ext4Daily = Number(primary.ext4_daily_avg_bytes) || 0;
    let usedPct = primary.used_percent >= 0 ? primary.used_percent : null;
    if (isExt4Est && sizeBytes > 0 && ext4Written > 0) {
      usedPct = Math.min(100, Math.round((ext4Written / (sizeBytes * factor)) * 100));
    }
    const remainPct = !isSmart && worstTyp === 11 ? 0 : (usedPct != null ? Math.max(0, 100 - usedPct) : null);
    const remainFrac = remainPct != null ? remainPct / 100 : null;
    const isOverNominal = Boolean(
      (!isSmart && worstTyp === 11) ||
      (isExt4Est && usedPct != null && usedPct >= 100) ||
      (!isExt4Est && remainPct === 0)
    );
    const daily = report.daily_io || {};
    let stableDaily = Number(daily.stable_daily_bytes) || 0;
    const totalWritten = Number(primary.total_written_bytes) || 0;
    const powerHours = Number(primary.power_on_hours) || 0;

    let remainBytes = null;
    let smartCalibrated = false;
    let tierCalibrated = false;
    let impliedTBW = null;
    if (isSmart && !isExt4Est && primary.smart_available && usedPct != null && usedPct >= 2 && totalWritten > 0) {
      const impliedTotal = totalWritten / (usedPct / 100);
      impliedTBW = impliedTotal / 1e12;
      remainBytes = Math.max(0, impliedTotal - totalWritten);
      smartCalibrated = true;
    } else if (isExt4Est && sizeBytes > 0 && ext4Written > 0) {
      remainBytes = Math.max(0, sizeBytes * factor - ext4Written);
    } else if (remainFrac != null && sizeBytes > 0) {
      if (!isSmart && daily.calibrated_tier_bytes > 0 && worstTyp >= 1 && worstTyp <= 10) {
        const remainTiers = Math.max(0, 11 - worstTyp);
        remainBytes = daily.calibrated_tier_bytes * remainTiers;
        tierCalibrated = true;
      } else {
        remainBytes = sizeBytes * factor * remainFrac;
      }
    }

    const trackedDays = Math.max(0, Number(daily.tracked_days) || 0);
    const trackedSecs = Math.max(0, Number(daily.tracked_seconds) || 0);
    const spikeDays = Math.max(0, Number(daily.spike_filtered_days) || 0);
    let usedExt4Daily = false;
    let usedHistSmart = false;
    let blendedWithExt4 = false;
    if (isExt4Est && ext4Daily >= 512) {
      stableDaily = ext4Daily;
      usedExt4Daily = true;
    } else if (!isSmart && ext4AgeDays >= 14 && ext4Daily >= 512 && (daily.confidence === "low" || trackedDays < 1)) {
      stableDaily = ext4Daily;
      usedExt4Daily = true;
    } else if (!isSmart && ext4AgeDays >= 14 && ext4Daily >= 512 && trackedDays >= 1 && trackedDays < 14 && stableDaily >= 512) {
      const localCap = Math.max(ext4Daily * 2.5, ext4Daily + 15 * 1024 * 1024 * 1024);
      const dampedLocal = Math.min(stableDaily, localCap);
      const wLocal = Math.max(0.05, Math.min(1, trackedDays / 14));
      stableDaily = dampedLocal * wLocal + ext4Daily * (1 - wLocal);
      blendedWithExt4 = true;
    } else if (!isSmart && (daily.confidence === "low" || trackedDays < 1) && ext4AgeDays >= 7 && ext4Daily >= 512) {
      stableDaily = ext4Daily;
      usedExt4Daily = true;
    } else if (stableDaily < 512 && isSmart && !isExt4Est && powerHours >= 24 && totalWritten > 0) {
      stableDaily = totalWritten / (powerHours / 24);
      usedHistSmart = true;
    } else if (stableDaily < 512 && !isSmart && ext4AgeDays >= 7 && ext4Daily >= 512) {
      stableDaily = ext4Daily;
      usedExt4Daily = true;
    }

    let estText = "样本积累中";
    let basisText = usedExt4Daily && !isExt4Est
      ? "基于 ext4 建盘 " + Math.round(ext4AgeDays) + " 天折算日均（本地基线建立中）"
      : blendedWithExt4
        ? "结合近 " + trackedDays + " 天与 ext4 建盘 " + Math.round(ext4AgeDays) + " 天历史日均平滑推算"
        : (daily.basis_label || "基于长期日均写入量保守预估");
    let confText = usedExt4Daily && !isExt4Est
      ? "ext4 实测 " + Math.round(ext4AgeDays) + " 天累计 " + fmtBytesHuman(ext4Written) + " · 本地基线建立中"
      : blendedWithExt4
        ? "已与 ext4 " + Math.round(ext4AgeDays) + " 天基线平滑融合（防单日更新尖峰误判）"
        : (daily.calibrated_note || daily.confidence_label || "样本统计中");

    const isThermalCrit = isThermalOnlyCritDev(primary, isSmart, isExt4Est);
    const isTrueCrit = Boolean(
      (!isSmart && primary.pre_eol_info === 3) ||
      (isSmart && !isExt4Est && (
        primary.critical_warning > 0 ||
        (primary.available_spare != null && primary.available_spare <= 10) ||
        primary.level === "crit"
      ))
    );
    let effectiveLevel = primary.level || "unknown";
    if (isTrueCrit) {
      effectiveLevel = "crit";
    } else if (isExt4Est) {
      effectiveLevel = isExt4Breaker ? "warn" : (!showEst || usedPct == null ? "unknown" : (usedPct >= 80 ? "warn" : "ok"));
    } else if (isOverNominal) {
      effectiveLevel = "warn";
    }

    const hasMeasuredWindow = Boolean(
      usedExt4Daily ||
      (daily.confidence && daily.confidence !== "low") ||
      (Number(daily.tracked_seconds) || 0) >= 60
    );

    let isWarmup = false;
    let estDays = null;
    if (isThermalCrit) {
      basisText = "硬盘温度传感器高危告警";
      estText = "严重过热";
      confText = "硬盘温度已超安全阈值 · 请尽快检查机箱散热风道与风扇";
    } else if (isTrueCrit) {
      basisText = "官方固件高危告警（以硬件状态为准）";
      estText = "临近失效";
      confText = "官方固件已触发高危告警 · 请优先备份系统配置与重要数据";
    } else if (isOverNominal) {
      basisText = isExt4Est
        ? "基于 ext4 累计写入与 " + factor + "× 保守基准"
        : (isSmart ? "基于 SMART 已用寿命百分比" : "基于 JEDEC life_time 磨损档位");
      estText = "超出标称";
      if (isExt4Est) {
        confText = "ext4 累计已写 " + fmtBytesHuman(ext4Written) + " · 超出 " + factor + "× 保守基准";
      } else if (!isSmart && primary.pre_eol_info === 1) {
        confText = "备用块仍正常 (EOL 0x01) · 并非立刻损坏";
      } else if (!isSmart && primary.pre_eol_info === 2) {
        confText = "备用块进入预警 (EOL 0x02) · 建议加强配置备份";
      } else if (isSmart) {
        confText = "已达标称耐写上限 · 建议结合备用块状态加强备份";
      }
    } else if (isExt4Est) {
      basisText = (isExt4Breaker ? "SMART 探测已熔断 · " : "") + (ext4AgeDays >= 1
        ? "基于 ext4 超级块建盘 " + Math.round(ext4AgeDays) + " 天累计写入保守估算"
        : "基于 ext4 超级块建盘累计写入保守估算");
      confText = (isExt4Breaker ? "SMART 探测超时已熔断 24h · " : "") + "ext4 实测已写 " + fmtBytesHuman(ext4Written) + " · 保守基准 " + factor + "×";
      if (!sizeBytes || remainBytes == null) {
        estText = "容量未知";
        effectiveLevel = isExt4Breaker ? "warn" : "unknown";
      } else if (ext4AgeDays < 1 && trackedDays < 1 && trackedSecs < 86400) {
        isWarmup = true;
        estText = "监测满 24h 解锁";
        basisText = "本地基线积累中（满 24 小时解锁年限估算）";
      } else if (stableDaily >= 512) {
        const days = remainBytes / stableDaily;
        estDays = days > 0 ? days : null;
        estText = fmtDaysHuman(days);
      } else if (hasMeasuredWindow) {
        estText = "写入过低，暂不估算";
      } else {
        isWarmup = true;
        estText = "样本积累中";
      }
    } else if (isSmart && !primary.smart_available) {
      estText = primary.level_label || "待 SMART 授权";
      confText = primary.headline || "开启 privileged: true 读取寿命";
    } else if (isSmart && primary.est_remain_days != null && primary.est_remain_days > 0) {
      estDays = primary.est_remain_days;
      estText = fmtDaysHuman(estDays);
      basisText = "基于 SMART 实测损耗率与日均写入预估";
      confText = impliedTBW ? "SMART 实测校准 · 推算总耐写 ~" + impliedTBW.toFixed(1) + " TBW" : "SMART 实测校准";
    } else if (smartCalibrated && powerHours >= 24) {
      const estHist = (powerHours / 24) * (remainPct / usedPct);
      const estDaily = (daily.confidence !== "low" && trackedDays >= 3 && Number(daily.stable_daily_bytes) > 1024) ? (remainBytes / Number(daily.stable_daily_bytes)) : 0;
      const chosen = estDaily > 0 ? (estDaily * 0.6 + estHist * 0.4) : estHist;
      estDays = chosen > 0 ? chosen : null;
      estText = fmtDaysHuman(chosen);
      basisText = estDaily > 0 ? "结合近期日均写入与 SMART 历史损耗率" : "基于 SMART 累计通电与已用损耗率推算";
      confText = "SMART 实测校准 · 推算总耐写 ~" + impliedTBW.toFixed(1) + " TBW";
    } else if (remainFrac == null) {
      estText = "寄存器未上报寿命";
      basisText = "当前固件寄存器未回报磨损百分比";
      confText = "请以官方备用块状态与实测写入量为准";
    } else if (remainBytes == null) {
      estText = "等待容量采样";
      basisText = "暂未读取到设备容量";
      confText = "请以官方备用块状态与实测写入量为准";
    } else if (!usedExt4Daily && !usedHistSmart && trackedDays < 1 && trackedSecs < 86400) {
      isWarmup = true;
      estText = "监测满 24h 解锁";
      basisText = "本地基线积累中（满 24 小时解锁年限估算）";
      confText = "连续监测满 1 天后自动解锁，防短期突发写入拉偏";
    } else if (remainBytes != null && stableDaily >= 512) {
      estDays = remainBytes / stableDaily;
      estText = fmtDaysHuman(estDays);
    } else if (remainBytes != null && hasMeasuredWindow) {
      estText = "写入过低，暂不估算";
    }
    if (spikeDays > 0 && !isThermalCrit && !isTrueCrit && !isOverNominal && estText !== "监测满 24h 解锁" && !String(confText).includes("尖峰")) {
      confText += " · 已平滑过滤 " + spikeDays + " 天高写尖峰";
    }

    if (showEst && !isTrueCrit && estDays != null && estDays > 0 && estDays < 180 && effectiveLevel === "ok") {
      effectiveLevel = "warn";
    }
    if (isExt4Breaker && effectiveLevel === "ok") {
      effectiveLevel = "warn";
    }

    let objBasis = isSmart ? "SMART 官方固件健康判定" : "JEDEC 寄存器硬件判定";
    let objHeadline = "健康良好";
    let objConf = "";
    if (isThermalCrit) {
      objBasis = "硬盘温度传感器高危告警";
      objHeadline = "严重过热";
      objConf = "硬盘温度已超安全阈值 · 请尽快检查机箱散热风道与风扇";
    } else if (isTrueCrit) {
      objBasis = "官方固件高危告警（以硬件状态为准）";
      objHeadline = "高危告警";
      objConf = !isSmart && primary.pre_eol_info === 3
        ? "官方备用块严重不足 (EOL 0x03) · 请优先备份系统配置"
        : "官方固件已触发高危告警 · 请优先备份系统配置与重要数据";
    } else if (isExt4Est) {
      objBasis = isExt4Breaker ? "SMART 超时已自动熔断 · ext4 实测追踪" : "ext4 超级块实测写入追踪";
      objHeadline = isExt4Breaker ? "探测已熔断" : "写入追踪中";
      objConf = (isExt4Breaker ? "SMART 探测超时避让中" : "无 SMART 透传") + " · 建盘累计写入 " + fmtBytesHuman(ext4Written) + (ext4AgeDays >= 1 ? "（建盘约 " + Math.round(ext4AgeDays) + " 天）" : "");
    } else if (isSmart && !primary.smart_available) {
      objHeadline = primary.level_label || "待 SMART 授权";
      objConf = primary.headline || "开启 privileged: true 读取寿命百分比与累计写入";
    } else if (isOverNominal) {
      objHeadline = "超出标称";
      objConf = !isSmart
        ? (primary.pre_eol_info === 1 ? "备用块仍正常 (EOL 0x01) · 并非立刻损坏" : (primary.pre_eol_info === 2 ? "备用块进入预警 (EOL 0x02) · 建议加强配置备份" : "已超标称 (0x0B) · 建议留意写入趋势"))
        : "已达标称耐写上限 · 建议结合备用块余量留意备份";
    } else if (!isSmart && primary.pre_eol_info === 2) {
      objHeadline = "备用块预警";
      objConf = "官方备用块进入预警 (EOL 0x02) · 建议排查高写进程并备份配置";
    } else if (effectiveLevel === "warn") {
      objHeadline = primary.level_label || "磨损偏高";
      objConf = !isSmart
        ? ("备用块正常 (EOL 0x01) · 磨损" + fmtTierSafe(worstTyp))
        : (primary.headline || "请结合硬件诊断持续留意");
    } else if (effectiveLevel === "ok") {
      objHeadline = "健康良好";
      objConf = !isSmart
        ? ("备用块正常 (EOL " + fmtEolHexSafe(primary.pre_eol_info) + ")" + (worstTyp >= 1 && worstTyp <= 10 ? " · 磨损" + fmtTierSafe(worstTyp) : ""))
        : ("SMART 正常" + (primary.available_spare != null ? " · 备用块 " + primary.available_spare + "%" : "") + (usedPct != null ? " · 已用 " + usedPct + "%" : ""));
    } else {
      objHeadline = "寄存器未上报";
      objConf = "当前设备未暴露寿命寄存器 · 写入统计正常";
    }

    return {
      showEst,
      dev: primary,
      isSmart,
      isExt4Est,
      isExt4Breaker,
      isTrueCrit,
      isThermalCrit,
      isWarmup,
      hasMeasuredWindow,
      smartCalibrated,
      tierCalibrated,
      usedExt4Daily,
      isOverNominal,
      effectiveLevel,
      worstTyp,
      usedPct,
      remainPct,
      stableDaily,
      remainBytes,
      estText,
      basisText,
      confText,
      objBasis,
      objHeadline,
      objConf,
      daily,
    };
  }

  // ---------- 1. 脱敏 Markdown 体检报告生成 ----------

  function buildMarkdown(report) {
    const lines = [];
    const levelLabel = LEVEL_TEXT[report.overall_level] || "未知";
    const factor = report.endurance_factor || 1000;
    lines.push("# NasVital 硬件健康体检报告（脱敏版）" + (report.demo ? " · 演示数据" : ""));
    lines.push("");
    lines.push("- **生成时间**：" + fmtDateShort(report.generated_at));
    lines.push("- **监测主机**：" + (report.host_label || "NAS 设备") + (report.demo ? "（演示数据）" : ""));
    lines.push("- **综合评级**：" + levelLabel + (report.overall_reason ? "（" + report.overall_reason + "）" : ""));
    lines.push("- **隐私处理**：" + (report.sanitized_notice || "已自动脱敏"));
    lines.push("");

    const secNums = ["一", "二", "三", "四"];
    let secIdx = 0;
    const nextSec = (title) => "## " + (secNums[secIdx++] || String(secIdx)) + "、" + title;

    const em = computePrimaryEMMCStats(report);
    if (em) {
      const isGenericSys = em.dev.kind === "nvme_sys" || em.dev.kind === "sata_sys";
      lines.push(nextSec(isGenericSys ? "系统盘健康总览" : "eMMC 系统盘健康总览"));
      lines.push("");
      (report.emmc || []).forEach((d) => {
        const extPart = d.ext4_total_written_bytes > 0
          ? " · ext4 建盘累计 " + fmtBytesHuman(d.ext4_total_written_bytes) + (d.ext4_hot_mount ? "（主力 " + d.ext4_hot_mount + " " + Number(d.ext4_hot_share || 0).toFixed(1) + "%）" : "")
          : "";
        const flashPart = d.flash_ref && d.flash_ref.nand_type ? " · 参考颗粒 " + d.flash_ref.nand_type : "";
        const dIsSmart = isSmartSysDev(d);
        const dIsExt4 = isExt4EstDev(d);
        const dLevel = em.dev && d.name === em.dev.name ? em.effectiveLevel : d.level;
        if (dIsExt4) {
          const roleTag = d.role ? " · " + d.role : "";
          const dBreaker = isExt4BreakerDev(d);
          if (!em.showEst) {
            const stTxt = dBreaker ? "需要关注 · SMART 探测已熔断（ext4 实测追踪）" : "健康待评估 · ext4 实测追踪";
            lines.push("- **" + d.name + "**" + (d.model ? "（" + d.model + "）" : "") + roleTag + "：" + stTxt + flashPart + extPart);
          } else {
            const dUsed = d.size_bytes > 0 && d.ext4_total_written_bytes > 0
              ? Math.min(100, Math.round((Number(d.ext4_total_written_bytes) / (Number(d.size_bytes) * factor)) * 100))
              : null;
            const dLvl = dBreaker ? "warn" : (dUsed == null ? "unknown" : (dUsed >= 80 ? "warn" : "ok"));
            const mdLvl = em.dev && d.name === em.dev.name && em.effectiveLevel === "warn" ? "warn" : dLvl;
            const rem = dUsed == null ? "未知" : (dUsed >= 100 ? "超出标称(" + factor + "×)" : Math.max(0, 100 - dUsed) + "%（" + factor + "×估算）");
            const breakerNote = dBreaker ? " · SMART 探测已熔断" : "";
            lines.push("- **" + d.name + "**" + (d.model ? "（" + d.model + "）" : "") + roleTag + "：" + (LEVEL_TEXT[mdLvl] || mdLvl) + breakerNote + " · 估算余量 " + rem + flashPart + extPart);
          }
        } else if (dIsSmart) {
          const rem = d.used_percent >= 0 ? Math.max(0, 100 - d.used_percent) + "%" : "未知";
          const roleTag = d.role ? " · " + d.role : "";
          const spareTxt = d.available_spare != null ? " · 备用块 " + d.available_spare + "%" : "";
          const wrTxt = d.total_written_bytes > 0 ? " · 累计写入 " + fmtBytesHuman(d.total_written_bytes) : "";
          const ageTxt = d.power_on_hours > 0 ? " · 已服役 " + fmtHoursAge(d.power_on_hours) : "";
          lines.push("- **" + d.name + "**" + (d.model ? "（" + d.model + "）" : "") + roleTag + "：" + (LEVEL_TEXT[dLevel] || dLevel) + " · 剩余健康 " + rem + flashPart + spareTxt + wrTxt + ageTxt + extPart);
        } else {
          const worst = validWorstLifeTime(d.life_time_typ_a, d.life_time_typ_b);
          const rem = worst === 11 ? "超出标称" : (d.used_percent >= 0 ? Math.max(0, 100 - d.used_percent) + "%" : "未知");
          lines.push("- **" + d.name + "**" + (d.model ? "（" + d.model + "）" : "") + "：" + (LEVEL_TEXT[dLevel] || dLevel) + " · 标称余量 " + rem + flashPart + " · 高速缓存(A) " + fmtTierSafe(d.life_time_typ_a) + " / 主存(B) " + fmtTierSafe(d.life_time_typ_b) + " · 备用块状态 EOL " + fmtEolHexSafe(d.pre_eol_info) + extPart);
        }
      });
      const multiTag = (report.emmc || []).length > 1 ? "（" + em.dev.name + "）" : "";
      const dailyDays = (em.daily && em.daily.days) || [];
      const windowCovered = (n) => dailyDays.slice(-n).some((d) => Number(d.tracked_secs) > 0);
      const fmtRateDay = (v, covered = em.hasMeasuredWindow) => (Number(v) > 0 ? fmtBytesHuman(v) + "/天" : (covered ? "0 B/天" : "采样中"));
      const has7Coverage = windowCovered(7);
      const has30Coverage = windowCovered(30);
      if (em.showEst) {
        const cleanConf = String(em.confText || "").replace(/（/g, " · ").replace(/）/g, "");
        lines.push("- **长期稳定预估剩余时长" + multiTag + "**：" + em.estText + (cleanConf ? "（" + cleanConf + "）" : ""));
      }
      const trackedDays = Number(em.daily.tracked_days) || 0;
      const trackedSecs = Number(em.daily.tracked_seconds) || 0;
      if (trackedDays >= 1) {
        const primaryRateLbl = em.usedExt4Daily ? "ext4 建盘日均 " : "";
        lines.push("- **稳定日均写入" + multiTag + "**：" + primaryRateLbl + fmtRateDay(em.stableDaily) + " · 近 7 天抗尖峰参考日均 " + fmtRateDay(em.daily.avg_daily_bytes_7d, has7Coverage) + " · 近 30 天抗尖峰参考日均 " + fmtRateDay(em.daily.avg_daily_bytes_30d, has30Coverage));
      } else {
        const durTxt = trackedSecs >= 3600
          ? (trackedSecs / 3600).toFixed(1) + " 小时"
          : Math.max(1, Math.round(trackedSecs / 60)) + " 分钟";
        if (em.isWarmup) {
          lines.push("- **稳定日均写入" + multiTag + "**：本地采样积累中" + (trackedSecs > 0 ? "（已测 " + durTxt + "，满 24 小时解锁稳定基线）" : "（等待建立基线）"));
        } else {
          const localPart = trackedSecs > 0
            ? " · 本地已测 " + durTxt + (em.usedExt4Daily && em.daily.stable_daily_bytes > 0 ? "（折算 " + fmtRateDay(em.daily.stable_daily_bytes) + "）" : "")
            : "";
          const primaryRateLbl = em.usedExt4Daily ? "ext4 建盘日均 " : "";
          lines.push("- **稳定日均写入" + multiTag + "**：" + primaryRateLbl + fmtRateDay(em.stableDaily) + localPart);
        }
      }
      if (em.daily.calibrated_note) {
        lines.push("- **实测校准**：" + em.daily.calibrated_note);
      }
      lines.push("");
    }

    const sys = report.system || {};
    const cpu = sys.cpu || {};
    const mem = sys.memory || {};
    lines.push(nextSec("主机实时负载快照"));
    lines.push("");
    lines.push("- **运行时长**：" + fmtUptimeShort(sys.uptime_seconds));
    if (cpu.available) {
      lines.push("- **CPU 占用**：" + (cpu.usage_percent || 0).toFixed(1) + "%（用户态 " + (cpu.user_percent || 0).toFixed(1) + "% · 系统 " + (cpu.system_percent || 0).toFixed(1) + "% · 磁盘等待 " + (cpu.iowait_percent || 0).toFixed(1) + "%）");
    }
    if (cpu.load_available) {
      lines.push("- **系统排队负荷**：" + (cpu.load_1 || 0).toFixed(2) + " / " + (cpu.load_5 || 0).toFixed(2) + " / " + (cpu.load_15 || 0).toFixed(2) + (cpu.cores ? "（" + cpu.cores + " 核）" : ""));
    }
    if (mem.available) {
      lines.push("- **内存占用**：" + (mem.usage_percent || 0).toFixed(1) + "%（" + (mem.used_mb / 1024).toFixed(2) + " / " + (mem.total_mb / 1024).toFixed(2) + " GB）");
    }
    const netAvailable = sys.rx_bytes_per_sec != null && sys.tx_bytes_per_sec != null;
    lines.push("- **实时网络吞吐**：" + (netAvailable ? "下行 " + fmtBpsHuman(sys.rx_bytes_per_sec) + " · 上行 " + fmtBpsHuman(sys.tx_bytes_per_sec) : "未采集"));
    const sysFansMd = sys.fans || [];
    const pwmSuffix = fanPWMSummary(sysFansMd);
    const hasMaxTemp = sys.max_temp_c != null && Number.isFinite(Number(sys.max_temp_c));
    if (hasMaxTemp) {
      let fanTxt = "";
      if (sysFansMd.length) {
        const maxRpm = Math.max(...sysFansMd.map((f) => Number(f.rpm) || 0));
        fanTxt = sysFansMd.length > 1
          ? " · 风扇实时转速 " + sysFansMd.length + " 路（当前最高 " + maxRpm + " RPM" + pwmSuffix + "）"
          : " · 风扇实时转速 " + maxRpm + " RPM" + pwmSuffix;
      }
      lines.push("- **传感器温度**：最高 " + Number(sys.max_temp_c).toFixed(1) + " °C" + fanTxt);
    } else if (sysFansMd.length) {
      const maxRpm = Math.max(...sysFansMd.map((f) => Number(f.rpm) || 0));
      lines.push("- **风扇实时转速**：" + (sysFansMd.length > 1 ? sysFansMd.length + " 路（当前最高 " + maxRpm + " RPM" + pwmSuffix + "）" : maxRpm + " RPM" + pwmSuffix));
    }
    lines.push("");

    if (report.top_writers && report.top_writers.length) {
      lines.push(nextSec("实时写入活跃进程 Top " + report.top_writers.length + "（优先展示系统盘进程）"));
      lines.push("");
      report.top_writers.forEach((w, idx) => {
        const tTag = w.target === "sysdisk" ? "[系统盘] " : w.target === "mixed" ? "[双盘] " : w.target === "datadisk" ? "[用户盘] " : "";
        lines.push((idx + 1) + ". " + tTag + "**" + w.name + "**" + (w.container ? "（" + w.container + "）" : "") + " — 实时 " + fmtBpsHuman(w.write_bytes_per_sec) + " · 累计 " + fmtBytesHuman(w.total_write_bytes));
        if (w.active_files && w.active_files.length) {
          lines.push("   - 活跃写入文件：`" + w.active_files[0] + "`");
        }
      });
      lines.push("");
    }

    const classifyDegradedDisk = (d) => {
      const sr = String((d && d.skip_reason) || "");
      const hl = String((d && d.health_headline) || "");
      if (sr === "breaker_timeout" || hl.includes("自动熔断")) return { kind: "breaker", label: "探测已熔断", level: "warn" };
      if (sr === "excluded" || hl.includes("手动排除")) return { kind: "excluded", label: "已排除 SMART", level: "unknown" };
      if (sr === "usb_skipped" || hl.includes("避让 SMART")) return { kind: "usb_skip", label: "USB 已避让", level: "unknown" };
      if (sr === "standby" || hl.includes("休眠")) return { kind: "standby", label: "休眠跳过", level: "unknown" };
      if (sr === "breaker_unsupported" || sr === "unsupported" || hl.includes("不支持")) return { kind: "unsupported", label: "不支持透传", level: "unknown" };
      return { kind: "unauth", label: "基础读取", level: "unknown" };
    };

    if (report.disks && report.disks.length) {
      lines.push(nextSec("物理硬盘健康档案"));
      lines.push("");
      report.disks.forEach((d) => {
        const cap = d.capacity_bytes > 0 ? fmtBytesHuman(d.capacity_bytes) : "容量未知";
        const age = Number.isFinite(d.power_on_hours)
          ? "已服役 " + fmtHoursAge(d.power_on_hours) + (d.power_on_hours >= 24 ? "（" + d.power_on_hours.toLocaleString("en-US") + " 小时）" : "")
          : "通电未知";
        const temp = diskTemperatureLabel(d, true);
        const deg = !d.available ? classifyDegradedDisk(d) : null;
        const status = d.available ? (LEVEL_TEXT[d.health_level] || LEVEL_TEXT.unknown) : deg.label;
        const isSSD = /nvme|ssd/i.test(d.kind || "");
        let detail = "";
        if (d.available && d.used_percent != null) {
          detail = " · 剩余寿命 " + Math.max(0, 100 - d.used_percent) + "%" + (report.show_lifespan_estimate && d.est_remain_days != null && d.est_remain_days > 0 ? "（" + fmtDaysHuman(d.est_remain_days) + "）" : "");
        } else if (d.available && isSSD) {
          detail = d.total_written_bytes > 0 ? " · 累计写入 " + fmtBytesHuman(d.total_written_bytes) : "";
        } else if (d.health_headline) {
          detail = " · " + d.health_headline;
        }
        if (d.available) detail += " · " + diskErrorLabel(d);
        const rolePart = d.system_role ? " · " + d.system_role : "";
        const metricsParts = d.available
          ? ["温度 " + temp, age]
          : [Number.isFinite(d.temp_c) ? "温度 " + temp : "", Number.isFinite(d.power_on_hours) ? age : ""].filter(Boolean);
        lines.push("- **" + d.device + "**（" + (d.model || d.kind) + " · " + cap + rolePart + "）：" + status + (metricsParts.length ? " · " + metricsParts.join(" · ") : "") + detail);
        if (d.lifespan_summary && (report.show_lifespan_estimate || !isSsdLifespanEstSummary(d))) {
          lines.push("  - 评估：" + d.lifespan_summary);
        }
      });
      lines.push("");
    }

    lines.push("---");
    lines.push("> " + (report.disclaimer || "本报告仅供日常运维参考，不构成专业检测结论或厂商售后凭证。"));
    lines.push("> Generated by NasVital " + fmtVersionTag(report.version) + " · https://github.com/songdone/NasVital");
    return lines.join("\n");
  }

  // ---------- 2. 高级手机长图海报 Canvas 渲染引擎 ----------

  const POSTER_THEMES = {
    obsidian: {
      bg: "#090B10",
      bgGlow: "rgba(224, 188, 117, 0.16)",
      bgGlow2: "rgba(64, 168, 152, 0.09)",
      cardBg: "rgba(18, 22, 33, 0.88)",
      cardBgAlt: "rgba(23, 28, 42, 0.90)",
      cardBorder: "rgba(255, 255, 255, 0.09)",
      heroBorder: "rgba(224, 188, 117, 0.36)",
      divider: "rgba(255, 255, 255, 0.09)",
      watermarkMode: "screen",
      watermarkAlphaMain: 0.085,
      watermarkAlphaEcho: 0.05,
      badgeBaseFill: "rgba(14, 18, 28, 0.94)",
      pillBaseFill: "rgba(15, 19, 30, 0.92)",
      accent: "#E0BC75",
      accentSoft: "rgba(224, 188, 117, 0.16)",
      text: "#F3F5FA",
      muted: "#A6B1C4",
      faint: "#8A96AD",
      ok: "#3EE0A5",
      okSoft: "rgba(52, 211, 153, 0.16)",
      warn: "#FCD056",
      warnSoft: "rgba(251, 191, 36, 0.18)",
      crit: "#FF8585",
      critSoft: "rgba(248, 113, 113, 0.18)",
      unknown: "#8B95A7",
      unknownSoft: "rgba(139, 149, 167, 0.14)",
      barTrack: "#1F2636",
      chartBar: "#58A6FF",
      chartBarAccent: "#E0BC75",
      shadow: "rgba(0, 0, 0, 0.42)",
    },
    ceramic: {
      bg: "#F5F2EB",
      bgGlow: "rgba(154, 111, 40, 0.11)",
      bgGlow2: "rgba(15, 118, 110, 0.07)",
      cardBg: "rgba(255, 255, 255, 0.90)",
      cardBgAlt: "rgba(250, 248, 243, 0.92)",
      cardBorder: "#E5DFD3",
      heroBorder: "rgba(154, 111, 40, 0.38)",
      divider: "#E8E2D6",
      watermarkMode: "multiply",
      watermarkAlphaMain: 0.055,
      watermarkAlphaEcho: 0.036,
      badgeBaseFill: "rgba(255, 255, 255, 0.96)",
      pillBaseFill: "rgba(255, 255, 255, 0.94)",
      accent: "#7D5618",
      accentSoft: "rgba(125, 86, 24, 0.11)",
      text: "#161922",
      muted: "#535C6E",
      faint: "#5E6778",
      ok: "#047857",
      okSoft: "rgba(4, 120, 87, 0.11)",
      warn: "#9A4306",
      warnSoft: "rgba(154, 67, 6, 0.12)",
      crit: "#B91C1C",
      critSoft: "rgba(185, 28, 28, 0.11)",
      unknown: "#475569",
      unknownSoft: "rgba(71, 85, 105, 0.12)",
      barTrack: "#ECE7DC",
      chartBar: "#0F766E",
      chartBarAccent: "#9A6F28",
      shadow: "rgba(22, 25, 34, 0.07)",
    },
  };

  function statusColors(T, lvl) {
    if (lvl === "ok") return { fg: T.ok, bg: T.okSoft };
    if (lvl === "warn") return { fg: T.warn, bg: T.warnSoft };
    if (lvl === "crit") return { fg: T.crit, bg: T.critSoft };
    return { fg: T.unknown, bg: T.unknownSoft };
  }

  function roundRectPath(ctx, x, y, w, h, r) {
    const rad = Math.min(r, w / 2, h / 2);
    ctx.beginPath();
    ctx.moveTo(x + rad, y);
    ctx.lineTo(x + w - rad, y);
    ctx.quadraticCurveTo(x + w, y, x + w, y + rad);
    ctx.lineTo(x + w, y + h - rad);
    ctx.quadraticCurveTo(x + w, y + h, x + w - rad, y + h);
    ctx.lineTo(x + rad, y + h);
    ctx.quadraticCurveTo(x, y + h, x, y + h - rad);
    ctx.lineTo(x, y + rad);
    ctx.quadraticCurveTo(x, y, x + rad, y);
    ctx.closePath();
  }

  function drawCard(ctx, T, x, y, w, h, r, borderCol, fillCol) {
    ctx.save();
    ctx.shadowColor = T.shadow;
    ctx.shadowBlur = 24;
    ctx.shadowOffsetY = 8;
    roundRectPath(ctx, x, y, w, h, r);
    ctx.fillStyle = fillCol || T.cardBg;
    ctx.fill();
    ctx.restore();

    roundRectPath(ctx, x, y, w, h, r);
    ctx.strokeStyle = borderCol || T.cardBorder;
    ctx.lineWidth = 1.5;
    ctx.stroke();
  }

  function drawPill(ctx, x, y, text, fg, bg, fontSize, baseFill) {
    ctx.save();
    ctx.font = "600 " + fontSize + "px " + FONT_SANS;
    const tw = ctx.measureText(text).width;
    const pw = tw + 24;
    const ph = fontSize + 14;
    if (baseFill) {
      roundRectPath(ctx, x, y, pw, ph, ph / 2);
      ctx.fillStyle = baseFill;
      ctx.fill();
    }
    roundRectPath(ctx, x, y, pw, ph, ph / 2);
    ctx.fillStyle = bg;
    ctx.fill();
    ctx.strokeStyle = fg;
    ctx.globalAlpha = 0.55;
    ctx.lineWidth = 1.2;
    ctx.stroke();
    ctx.globalAlpha = 1;
    ctx.fillStyle = fg;
    ctx.textBaseline = "middle";
    ctx.fillText(text, x + 12, y + ph / 2 + 0.5);
    ctx.restore();
    return pw;
  }

  function fitText(ctx, text, maxW) {
    const s = String(text || "");
    if (ctx.measureText(s).width <= maxW) return s;
    let lo = 0;
    let hi = s.length;
    while (lo < hi) {
      const mid = Math.ceil((lo + hi) / 2);
      if (ctx.measureText(s.slice(0, mid) + "…").width <= maxW) lo = mid;
      else hi = mid - 1;
    }
    return s.slice(0, Math.max(1, lo)) + "…";
  }

  function loadImageAsset(src) {
    return new Promise((resolve) => {
      const img = new Image();
      img.onload = () => resolve(img);
      img.onerror = () => resolve(null);
      img.src = src;
    });
  }

  // 把高清图形 Logo 放大并叠加径向羽化遮罩，像金属暗纹一样自然融入背景，不留硬边
  function createSoftWatermarkCanvas(img, size) {
    const off = document.createElement("canvas");
    off.width = size;
    off.height = size;
    const octx = off.getContext("2d");
    octx.drawImage(img, 0, 0, size, size);
    octx.globalCompositeOperation = "destination-in";
    const rad = octx.createRadialGradient(size / 2, size / 2, size * 0.12, size / 2, size / 2, size * 0.5);
    rad.addColorStop(0, "rgba(0, 0, 0, 1)");
    rad.addColorStop(0.58, "rgba(0, 0, 0, 0.85)");
    rad.addColorStop(0.86, "rgba(0, 0, 0, 0.25)");
    rad.addColorStop(1, "rgba(0, 0, 0, 0)");
    octx.fillStyle = rad;
    octx.fillRect(0, 0, size, size);
    return off;
  }

  function drawWatermarkLogo(ctx, softLogo, cx, cy, size, rotDeg, alpha, compositeOp) {
    if (!softLogo) return;
    ctx.save();
    ctx.translate(cx, cy);
    ctx.rotate((rotDeg * Math.PI) / 180);
    ctx.globalAlpha = alpha;
    if (compositeOp) ctx.globalCompositeOperation = compositeOp;
    ctx.drawImage(softLogo, -size / 2, -size / 2, size, size);
    ctx.restore();
  }

  let posterRenderSeq = 0;

  async function renderPoster(canvas, report, themeName) {
    const mySeq = ++posterRenderSeq;
    const T = POSTER_THEMES[themeName] || POSTER_THEMES.obsidian;
    const W = 1080;
    const SCALE = 1.5; // 1620px 视网膜级清晰输出，兼顾微信/论坛清晰度与合理体积
    const PAD = 56;
    const CW = W - PAD * 2; // 968px

    const em = computePrimaryEMMCStats(report);
    const writers = (report.top_writers || []).slice(0, 5);
    const allDisks = report.disks || [];
    const allDisksCount = allDisks.length;
    const diskSevRank = { crit: 3, warn: 2, ok: 1, unknown: 0 };
    const posterDiskRank = (d) => {
      if (d.available) return diskSevRank[d.health_level] || 0;
      const sr = String(d.skip_reason || "").toLowerCase();
      const hl = String(d.health_headline || "");
      if (sr === "breaker_timeout" || hl.includes("熔断")) return 2;
      return 0;
    };
    const disks = allDisks
      .map((d, idx) => ({ d, idx }))
      .sort((a, b) => {
        const ra = posterDiskRank(a.d);
        const rb = posterDiskRank(b.d);
        if (rb !== ra) return rb - ra;
        return a.idx - b.idx;
      })
      .slice(0, 8)
      .map((item) => item.d);

    const [logoFull, logoSmall] = await Promise.all([
      loadImageAsset("assets/img/logo.png"),
      loadImageAsset("assets/img/logo-sm.png"),
    ]);
    // 若加载期间触发了更新的渲染请求（例如快速切主题或切换脱敏开关），放弃旧渲染避免双绘串画
    if (mySeq !== posterRenderSeq) return;

    // 精确预计算各区块高度，避免底部空白或圆环与 KPI 卡片重叠
    const mastheadH = 236;
    const gap = 28;
    const emmcH = em ? 552 : 0;
    const sysH = 264;
    const writersH = writers.length ? (104 + writers.length * 64 + (writers[0] && writers[0].active_files && writers[0].active_files.length ? 34 : 0)) : 0;
    const disksH = disks.length ? (96 + disks.length * 136 + (disks.length - 1) * 14) : 0;
    const footerH = 192;

    let totalH = PAD + mastheadH;
    if (emmcH) totalH += gap + emmcH;
    totalH += gap + sysH;
    if (writersH) totalH += gap + writersH;
    if (disksH) totalH += gap + disksH;
    totalH += gap + footerH + 24;

    canvas.width = Math.round(W * SCALE);
    canvas.height = Math.round(totalH * SCALE);
    const ctx = canvas.getContext("2d");
    ctx.setTransform(SCALE, 0, 0, SCALE, 0, 0);

    // 1. 奢华质感底色 + 氛围光晕 + 放大图形 Logo 水印融入背景（无横竖细线网格）
    ctx.fillStyle = T.bg;
    ctx.fillRect(0, 0, W, totalH);

    const g1 = ctx.createRadialGradient(W * 0.78, 160, 20, W * 0.72, 180, 680);
    g1.addColorStop(0, T.bgGlow);
    g1.addColorStop(1, "transparent");
    ctx.fillStyle = g1;
    ctx.fillRect(0, 0, W, 860);

    const g2 = ctx.createRadialGradient(W * 0.16, totalH - 420, 10, W * 0.2, totalH - 420, 560);
    g2.addColorStop(0, T.bgGlow2);
    g2.addColorStop(1, "transparent");
    ctx.fillStyle = g2;
    ctx.fillRect(0, 0, W, totalH);

    const logoImg = logoSmall || logoFull;
    const softWatermark = (logoFull || logoSmall) ? createSoftWatermarkCanvas(logoFull || logoSmall, 640) : null;

    // 顶部右上角与底部左下角放大图形 Logo 暗纹，低透明轻柔融入海报背景
    drawWatermarkLogo(ctx, softWatermark, W - 70, 236, 620, -10, T.watermarkAlphaMain, T.watermarkMode);
    drawWatermarkLogo(ctx, softWatermark, 118, totalH - 410, 520, 12, T.watermarkAlphaEcho, T.watermarkMode);

    // 外框精装细线
    roundRectPath(ctx, 22, 22, W - 44, totalH - 44, 30);
    ctx.strokeStyle = T.heroBorder;
    ctx.globalAlpha = 0.45;
    ctx.lineWidth = 1;
    ctx.stroke();
    ctx.globalAlpha = 1;

    // 2. 报头 Masthead
    let y = PAD;
    // 顶部眉标与隐私保护印章
    if (logoImg) {
      ctx.save();
      roundRectPath(ctx, PAD, y, 44, 44, 11);
      ctx.clip();
      ctx.drawImage(logoImg, PAD, y, 44, 44);
      ctx.restore();
    } else {
      roundRectPath(ctx, PAD, y, 44, 44, 11);
      ctx.fillStyle = T.accentSoft;
      ctx.fill();
      ctx.fillStyle = T.accent;
      ctx.font = "700 22px " + FONT_SANS;
      ctx.textBaseline = "middle";
      ctx.fillText("N", PAD + 14, y + 23);
    }

    ctx.fillStyle = T.accent;
    ctx.font = "700 18px " + FONT_MONO;
    ctx.textBaseline = "top";
    ctx.fillText("NASVITAL · HARDWARE HEALTH DOSSIER", PAD + 58, y + 4);

    ctx.fillStyle = T.faint;
    ctx.font = "500 16px " + FONT_SANS;
    const hostMetaLine = fmtDateShort(report.generated_at) + "  ·  " + (report.host_label || "NAS 设备");
    ctx.fillText(fitText(ctx, hostMetaLine, CW - 260), PAD + 58, y + 27);

    // 右上角脱敏章（加近不透明底座，确保在暗纹上方锐利清晰）
    const privText = report.demo ? "演示数据 · 已脱敏" : "已脱敏 · 隐私安全";
    ctx.font = "600 16px " + FONT_SANS;
    const privW = ctx.measureText(privText).width + 26;
    drawPill(ctx, W - PAD - privW, y + 6, privText, T.accent, T.accentSoft, 16, T.pillBaseFill);

    // 主标题 + 综合评级大印章
    const titleY = y + 84;
    ctx.fillStyle = T.text;
    ctx.font = "800 50px " + FONT_SANS;
    ctx.textBaseline = "top";
    ctx.fillText("NAS 硬件健康体检报告", PAD, titleY);

    ctx.fillStyle = T.muted;
    ctx.font = "500 21px " + FONT_SANS;
    const emSysName = em && (em.dev.kind === "nvme_sys" || em.dev.kind === "sata_sys") ? "系统盘 · " : (em ? "eMMC 系统盘 · " : "");
    const subSummary =
      emSysName +
      "主机实时负载 · " +
      (allDisksCount ? allDisksCount + " 块物理硬盘体检" : "存储系统巡检");
    ctx.fillText(subSummary, PAD, titleY + 66);

    // 右侧综合评级卡片章（先铺近不透明磨砂底再叠状态色，彻底隔绝底层 Logo 干扰）
    const ov = statusColors(T, report.overall_level);
    const ovLabel = LEVEL_TEXT[report.overall_level] || "巡检完成";
    const ovReason = report.overall_reason || "综合体检结论";
    const badgeW = 224;
    const badgeH = 104;
    const badgeX = W - PAD - badgeW;
    const badgeY = titleY - 4;
    ctx.save();
    ctx.shadowColor = T.shadow;
    ctx.shadowBlur = 18;
    ctx.shadowOffsetY = 6;
    roundRectPath(ctx, badgeX, badgeY, badgeW, badgeH, 18);
    ctx.fillStyle = T.badgeBaseFill;
    ctx.fill();
    ctx.restore();

    roundRectPath(ctx, badgeX, badgeY, badgeW, badgeH, 18);
    ctx.fillStyle = ov.bg;
    ctx.fill();
    ctx.strokeStyle = ov.fg;
    ctx.lineWidth = 1.8;
    ctx.stroke();

    ctx.fillStyle = T.muted;
    ctx.font = "600 14px " + FONT_SANS;
    ctx.textAlign = "center";
    ctx.fillText("综合体检结论", badgeX + badgeW / 2, badgeY + 14);

    ctx.fillStyle = ov.fg;
    ctx.font = "800 30px " + FONT_SANS;
    ctx.fillText(ovLabel, badgeX + badgeW / 2, badgeY + 37);

    ctx.fillStyle = T.text;
    ctx.globalAlpha = 0.85;
    ctx.font = "500 13px " + FONT_SANS;
    ctx.fillText(fitText(ctx, ovReason, badgeW - 22), badgeX + badgeW / 2, badgeY + 76);
    ctx.globalAlpha = 1;
    ctx.textAlign = "left";

    // 报头底部分隔金线
    const lineGrad = ctx.createLinearGradient(PAD, 0, W - PAD, 0);
    lineGrad.addColorStop(0, T.accent);
    lineGrad.addColorStop(0.55, T.divider);
    lineGrad.addColorStop(1, "transparent");
    ctx.fillStyle = lineGrad;
    ctx.fillRect(PAD, y + mastheadH - 6, CW, 2);

    y += mastheadH;

    // 3. Hero Card: eMMC 系统盘健康 + 内嵌 30 天每日写入柱状图
    if (em) {
      y += gap;
      drawCard(ctx, T, PAD, y, CW, emmcH, 24, T.heroBorder, T.cardBg);

      // 卡片眉标
      ctx.fillStyle = T.accent;
      ctx.font = "700 17px " + FONT_SANS;
      ctx.textBaseline = "top";
      const sec01Title = em.dev.kind === "emmc_nvme_bridge"
        ? "01  eMMC 系统盘健康（BayHub 桥接）"
        : (em.dev.kind === "nvme_sys" || em.dev.kind === "sata_sys"
          ? (em.showEst ? "01  系统盘健康与长期寿命预估" : "01  系统盘健康体检")
          : (em.showEst ? "01  eMMC 系统盘健康与长期寿命预估" : "01  eMMC 系统盘健康体检"));
      ctx.fillText(sec01Title, PAD + 32, y + 26);

      ctx.fillStyle = T.faint;
      ctx.font = "600 15px " + FONT_MONO;
      ctx.textAlign = "right";
      const rightMeta = em.dev.name + (em.dev.role ? " (" + em.dev.role + ")" : "") + (em.dev.model ? " · " + em.dev.model : "");
      ctx.fillText(fitText(ctx, rightMeta, 480), PAD + CW - 32, y + 27);
      ctx.textAlign = "left";

      // 左侧精密圆环仪表
      const cx = PAD + 132;
      const cy = y + 162;
      const rad = 76;
      const emCol = statusColors(T, em.effectiveLevel);
      const isExt4Obj = !em.showEst && em.isExt4Est;
      const pct = !isExt4Obj && em.remainPct != null ? Math.max(0, Math.min(100, em.remainPct)) : 0;

      // 外圈细刻度装饰环
      ctx.save();
      ctx.beginPath();
      ctx.arc(cx, cy, rad + 13, 0, Math.PI * 2);
      ctx.strokeStyle = T.divider;
      ctx.setLineDash([2, 8]);
      ctx.lineWidth = 2;
      ctx.stroke();
      ctx.restore();

      // 底轨道
      ctx.beginPath();
      ctx.arc(cx, cy, rad, 0, Math.PI * 2);
      ctx.strokeStyle = T.barTrack;
      ctx.lineWidth = 14;
      ctx.stroke();

      // 进度弧
      if (pct > 0) {
        ctx.beginPath();
        ctx.arc(cx, cy, rad, -Math.PI / 2, -Math.PI / 2 + (Math.PI * 2 * pct) / 100);
        ctx.strokeStyle = emCol.fg;
        ctx.lineWidth = 14;
        ctx.lineCap = "round";
        ctx.stroke();
      }

      const isOverNom = !isExt4Obj && em.isOverNominal;
      ctx.textAlign = "center";
      ctx.fillStyle = T.text;
      ctx.font = (isOverNom || isExt4Obj) ? ("800 32px " + FONT_SANS) : ("800 40px " + FONT_SANS);
      ctx.textBaseline = "middle";
      ctx.fillText(isExt4Obj ? (em.isExt4Breaker ? "熔断" : "ext4") : (isOverNom ? "超标称" : (em.remainPct != null ? pct + "%" : "--")), cx, cy - 8);
      ctx.fillStyle = T.muted;
      ctx.font = "600 15px " + FONT_SANS;
      ctx.fillText(isExt4Obj ? (em.isExt4Breaker ? "SMART避让" : "实测追踪") : (isOverNom ? "100%+ 标称" : "标称余量"), cx, cy + 26);
      ctx.textAlign = "left";
      ctx.textBaseline = "top";

      // 右侧核心结论（默认关闭年限估算时展示客观硬件判定）
      const rx = PAD + 252;
      ctx.fillStyle = T.muted;
      ctx.font = "600 17px " + FONT_SANS;
      ctx.fillText(fitText(ctx, em.showEst ? em.basisText : em.objBasis, 640), rx, y + 76);

      ctx.fillStyle = emCol.fg;
      ctx.font = "800 52px " + FONT_SANS;
      ctx.fillText(em.showEst ? em.estText : em.objHeadline, rx, y + 106);

      ctx.font = "600 16px " + FONT_SANS;
      drawPill(ctx, rx, y + 174, fitText(ctx, em.showEst ? em.confText : em.objConf, 630), T.accent, T.accentSoft, 16);

      // 3 个关键 KPI 格
      const midKv = em.isExt4Est
        ? {
            k: "ext4 建盘累计写入",
            v: fmtBytesHuman(em.dev.ext4_total_written_bytes) + (em.dev.ext4_age_days >= 1 ? " / 建盘" + Math.round(em.dev.ext4_age_days) + "天" : ""),
          }
        : em.isSmart
          ? {
              k: em.dev.available_spare != null ? "已用寿命 / 备用块" : "已用寿命 / 累计写入",
              v: em.dev.available_spare != null
                ? (em.dev.used_percent >= 0 ? em.dev.used_percent + "%" : "—") + " / " + em.dev.available_spare + "%"
                : (em.dev.used_percent >= 0 ? em.dev.used_percent + "%" : "—") + " / " + fmtBytesHuman(em.dev.total_written_bytes),
            }
          : { k: "高速缓存(A) / 主存(B)", v: fmtTierSafe(em.dev.life_time_typ_a) + " / " + fmtTierSafe(em.dev.life_time_typ_b) };
      const thirdKv = em.showEst
        ? { k: em.smartCalibrated ? "推算剩余可写额度" : (em.tierCalibrated ? "实测校准剩余额度" : "保守剩余可写额度"), v: em.remainBytes != null ? fmtBytesHuman(em.remainBytes) : "—" }
        : (!em.isSmart
          ? {
              k: "官方备用块 (EOL)",
              v: em.dev.pre_eol_info === 1 ? "正常 (0x01)" : (em.dev.pre_eol_info === 2 ? "预警 (0x02)" : (em.dev.pre_eol_info === 3 ? "告急 (0x03)" : fmtEolHexSafe(em.dev.pre_eol_info))),
            }
          : (em.dev.size_bytes > 0
            ? { k: "系统盘标称容量", v: fmtBytesHuman(em.dev.size_bytes) }
            : { k: "通电服役时长", v: fmtHoursAge(em.dev.power_on_hours) }));
      const kvs = [
        { k: em.usedExt4Daily ? "建盘至今折算日均" : "长期稳定日均写入", v: em.isWarmup ? "采样中" : (em.stableDaily > 0 ? fmtBytesHuman(em.stableDaily) + "/天" : (em.hasMeasuredWindow ? "0 B/天" : "采样中")) },
        midKv,
        thirdKv,
      ];
      const kvY = y + 264;
      const kvW = (CW - 64 - 24) / 3;
      kvs.forEach((item, i) => {
        const kx = PAD + 32 + i * (kvW + 12);
        roundRectPath(ctx, kx, kvY, kvW, 74, 14);
        ctx.fillStyle = T.cardBgAlt;
        ctx.fill();
        ctx.strokeStyle = T.cardBorder;
        ctx.lineWidth = 1;
        ctx.stroke();

        ctx.fillStyle = T.faint;
        ctx.font = "500 15px " + FONT_SANS;
        ctx.fillText(item.k, kx + 16, kvY + 14);
        ctx.fillStyle = T.text;
        ctx.font = "700 22px " + FONT_SANS;
        ctx.fillText(fitText(ctx, item.v, kvW - 32), kx + 16, kvY + 40);
      });

      // 内嵌近 30 天每日写入柱状图
      const chartX = PAD + 32;
      const chartY = y + 360;
      const chartW = CW - 64;
      const chartH = 160;
      roundRectPath(ctx, chartX, chartY, chartW, chartH, 16);
      ctx.fillStyle = T.cardBgAlt;
      ctx.fill();
      ctx.strokeStyle = T.cardBorder;
      ctx.lineWidth = 1;
      ctx.stroke();

      ctx.fillStyle = T.muted;
      ctx.font = "600 15px " + FONT_SANS;
      ctx.fillText("近 30 天每日写入走势", chartX + 18, chartY + 14);

      const daysArr = (em.daily && em.daily.days) || [];
      const hasDailyData = Boolean(
        (em.daily && ((em.daily.tracked_days || 0) > 0 || (em.daily.tracked_seconds || 0) > 0)) ||
        daysArr.some((d) => Number(d.written_bytes) > 0 || Number(d.tracked_secs) > 0)
      );
      if (daysArr.length && hasDailyData) {
        const vals = daysArr.map((d) => (Number(d.written_bytes) || 0) / 1e9);
        const records = daysArr.map((d) => Number(d.tracked_secs) > 0 || Number(d.written_bytes) > 0 || Number(d.untimed_bytes) > 0);
        const avgGB = (Number(em.daily.avg_daily_bytes_30d || em.daily.stable_daily_bytes || em.stableDaily) || 0) / 1e9;
        const activeDays = records.filter(Boolean).length;
        const multiDay = activeDays >= 2;
        const spikeMult = Number(report.spike_multiplier) || 2.5;
        const warnGB = Number(report.daily_write_warn_gb) || 20;
        const isEMMCTarget = !em.isSmart || em.dev.kind === "emmc_nvme_bridge" || em.dev.kind === "emmc_sata_bridge";
        const maxBarGB = Math.max(0, ...vals);
        const maxGB = multiDay ? Math.max(0.2, maxBarGB, avgGB * 1.4) : Math.max(0.05, maxBarGB * 1.25);

        ctx.textAlign = "right";
        ctx.fillStyle = T.faint;
        ctx.font = "600 14px " + FONT_MONO;
        let chartSummaryText = "";
        if (multiDay) {
          chartSummaryText = "抗尖峰参考日均 " + avgGB.toFixed(2) + " GB/天 · 单日最高 " + maxBarGB.toFixed(2) + " GB";
        } else {
          const todayB = em.daily.today_written_bytes;
          const todaySecs = Number(em.daily.today_tracked_seconds) || 0;
          const durTxt = todaySecs >= 3600
            ? (todaySecs / 3600).toFixed(1) + " 小时"
            : todaySecs >= 60 ? Math.floor(todaySecs / 60) + " 分钟" : todaySecs + " 秒";
          chartSummaryText = todaySecs > 0 || todayB > 0
            ? "今日已写 " + fmtBytesHuman(todayB) + (todaySecs > 0 ? "（已测 " + durTxt + "）" : "")
            : "今日采样待积累";
        }
        ctx.fillText(fitText(ctx, chartSummaryText, chartW - 220), chartX + chartW - 18, chartY + 15);
        ctx.textAlign = "left";

        const px = chartX + 20;
        const py = chartY + 48;
        const pw = chartW - 40;
        const ph = 82;

        // 抗尖峰参考日均虚线
        if (multiDay && avgGB > 0) {
          const avgY = py + ph * (1 - Math.min(1, avgGB / maxGB));
          ctx.save();
          ctx.beginPath();
          ctx.setLineDash([5, 5]);
          ctx.moveTo(px, avgY);
          ctx.lineTo(px + pw, avgY);
          ctx.strokeStyle = T.accent;
          ctx.globalAlpha = 0.55;
          ctx.lineWidth = 1.4;
          ctx.stroke();
          ctx.restore();
        }

        const slot = pw / daysArr.length;
        const bw = Math.max(8, slot - 7);
        vals.forEach((v, idx) => {
          if (!records[idx]) return;
          const bx = px + idx * slot + (slot - bw) / 2;
          const bh = v > 0 ? Math.max(5, (v / maxGB) * ph) : 3;
          const by = py + ph - bh;
          const isSpike = v > 0 && ((avgGB > 0 && v >= avgGB * spikeMult) || (isEMMCTarget && v >= warnGB));
          ctx.fillStyle = v <= 0 ? T.barTrack : (isSpike ? T.warn : T.chartBarAccent);
          roundRectPath(ctx, bx, by, bw, bh, 4);
          ctx.fill();
        });

        // 底部首尾日期刻度
        ctx.fillStyle = T.faint;
        ctx.font = "500 13px " + FONT_MONO;
        const dFirst = daysArr[0].date ? daysArr[0].date.slice(5) : "";
        const dMid = daysArr[Math.floor(daysArr.length / 2)].date ? daysArr[Math.floor(daysArr.length / 2)].date.slice(5) : "";
        const dLast = daysArr[daysArr.length - 1].date ? daysArr[daysArr.length - 1].date.slice(5) : "";
        ctx.fillText(dFirst, px, chartY + chartH - 22);
        ctx.textAlign = "center";
        ctx.fillText(dMid, px + pw / 2, chartY + chartH - 22);
        ctx.textAlign = "right";
        ctx.fillText(dLast, px + pw, chartY + chartH - 22);
        ctx.textAlign = "left";
      } else {
        ctx.fillStyle = T.faint;
        ctx.font = "500 16px " + FONT_SANS;
        ctx.fillText("日写入样本积累中，持续运行后自动绘制 30 天柱状图", chartX + 18, chartY + 76);
      }

      y += emmcH;
    }

    // 4. Card: 主机实时负载快照（2x2 精致触感磁贴）
    y += gap;
    drawCard(ctx, T, PAD, y, CW, sysH, 24, T.cardBorder, T.cardBg);

    const secNumSys = em ? "02" : "01";
    ctx.fillStyle = T.accent;
    ctx.font = "700 17px " + FONT_SANS;
    ctx.textBaseline = "top";
    ctx.fillText(secNumSys + "  主机实时负载与散热快照", PAD + 32, y + 26);

    const sys = report.system || {};
    const cpu = sys.cpu || {};
    const mem = sys.memory || {};
    ctx.fillStyle = T.faint;
    ctx.font = "600 15px " + FONT_SANS;
    ctx.textAlign = "right";
    ctx.fillText("已连续运行 " + fmtUptimeShort(sys.uptime_seconds), PAD + CW - 32, y + 27);
    ctx.textAlign = "left";

    const sysFans = sys.fans || [];
    const fanMaxRpm = sysFans.length ? Math.max(...sysFans.map((f) => Number(f.rpm) || 0)) : 0;
    const fanPwmSuffix = fanPWMSummary(sysFans);
    const fanText = sysFans.length
      ? ("风扇实时转速 " + (sysFans.length > 1 ? sysFans.length + " 路当前最高 " : "") + fanMaxRpm + " RPM" + fanPwmSuffix)
      : "未读取风扇转速";

    const bento = [
      {
        label: "CPU 总占用",
        val: cpu.available ? (cpu.usage_percent || 0).toFixed(1) + "%" : "—",
        sub: cpu.available ? "磁盘等待 " + (cpu.iowait_percent || 0).toFixed(1) + "%" + (cpu.load_available ? " · 排队负荷 " + cpu.load_1.toFixed(2) : "") : "未采集",
      },
      {
        label: "内存与缓存占用",
        val: mem.available ? (mem.usage_percent || 0).toFixed(1) + "%" : "—",
        sub: mem.available ? "已用 " + (mem.used_mb / 1024).toFixed(2) + " / " + (mem.total_mb / 1024).toFixed(2) + " GB · 缓存 " + ((mem.cached_mb || 0) / 1024).toFixed(2) + " GB" : "未采集",
      },
      {
        label: "物理网卡实时吞吐",
        val: "↓ " + fmtBpsHuman(sys.rx_bytes_per_sec) + "   ↑ " + fmtBpsHuman(sys.tx_bytes_per_sec),
        sub: sys.rx_bytes_per_sec != null && sys.tx_bytes_per_sec != null ? "实时下行与上行速率快照" : "实时网络吞吐未采集",
        smallVal: true,
      },
      {
        label: "最高温区温度与风扇",
        val: sys.max_temp_c != null && Number.isFinite(Number(sys.max_temp_c)) ? Number(sys.max_temp_c).toFixed(1) + " °C" : "—",
        sub: fanText + (sys.zones && sys.zones.length ? " · 监测 " + sys.zones.length + " 路温感" : ""),
      },
    ];

    const bw2 = (CW - 64 - 16) / 2;
    const bh2 = 84;
    bento.forEach((b, idx) => {
      const col = idx % 2;
      const row = Math.floor(idx / 2);
      const bx = PAD + 32 + col * (bw2 + 16);
      const by = y + 68 + row * (bh2 + 14);
      roundRectPath(ctx, bx, by, bw2, bh2, 14);
      ctx.fillStyle = T.cardBgAlt;
      ctx.fill();
      ctx.strokeStyle = T.cardBorder;
      ctx.lineWidth = 1;
      ctx.stroke();

      ctx.fillStyle = T.faint;
      ctx.font = "600 15px " + FONT_SANS;
      ctx.fillText(b.label, bx + 18, by + 13);

      ctx.fillStyle = T.text;
      ctx.font = (b.smallVal ? "700 21px " : "800 28px ") + FONT_SANS;
      ctx.fillText(fitText(ctx, b.val, bw2 - 36), bx + 18, by + (b.smallVal ? 36 : 32));

      ctx.fillStyle = T.muted;
      ctx.font = "500 13px " + FONT_SANS;
      ctx.fillText(fitText(ctx, b.sub, bw2 - 36), bx + 18, by + 63);
    });
    y += sysH;

    // 5. Card: 写入排行 Top 5 进程/容器
    if (writers.length) {
      y += gap;
      drawCard(ctx, T, PAD, y, CW, writersH, 24, T.cardBorder, T.cardBg);

      const secNumW = em ? "03" : "02";
      ctx.fillStyle = T.accent;
      ctx.font = "700 17px " + FONT_SANS;
      ctx.fillText(secNumW + "  活跃写入排行（进程 / 容器 Top " + writers.length + "）", PAD + 32, y + 26);

      const maxBps = Math.max(1, ...writers.map((w) => Number(w.write_bytes_per_sec) || 0));
      let wy = y + 72;
      writers.forEach((w, idx) => {
        const rankStr = idx < 9 ? "0" + (idx + 1) : String(idx + 1);
        roundRectPath(ctx, PAD + 32, wy + 2, 34, 30, 8);
        ctx.fillStyle = idx === 0 ? T.accentSoft : T.cardBgAlt;
        ctx.fill();
        ctx.fillStyle = idx === 0 ? T.accent : T.muted;
        ctx.font = "700 15px " + FONT_MONO;
        ctx.textAlign = "center";
        ctx.fillText(rankStr, PAD + 49, wy + 10);
        ctx.textAlign = "left";

        ctx.fillStyle = T.text;
        ctx.font = "700 19px " + FONT_SANS;
        const targetBadge = w.target === "sysdisk" ? "[系统盘] " : w.target === "mixed" ? "[双盘] " : w.target === "datadisk" ? "[用户盘] " : "";
        const titleStr = targetBadge + ((w.container && w.container !== w.name) ? w.name + "  ·  " + w.container : w.name);
        ctx.fillText(fitText(ctx, titleStr, 540), PAD + 78, wy + 5);

        ctx.textAlign = "right";
        ctx.fillStyle = idx === 0 ? T.accent : T.ok;
        ctx.font = "700 18px " + FONT_MONO;
        ctx.fillText(fmtBpsHuman(w.write_bytes_per_sec), PAD + CW - 32, wy + 4);
        ctx.fillStyle = T.faint;
        ctx.font = "500 14px " + FONT_SANS;
        ctx.fillText("累计 " + fmtBytesHuman(w.total_write_bytes), PAD + CW - 32, wy + 27);
        ctx.textAlign = "left";

        // 细进度条
        const trackX = PAD + 78;
        const trackY = wy + 38;
        const trackW = CW - 270;
        roundRectPath(ctx, trackX, trackY, trackW, 8, 4);
        ctx.fillStyle = T.barTrack;
        ctx.fill();
        const fillW = Math.max(10, ((Number(w.write_bytes_per_sec) || 0) / maxBps) * trackW);
        roundRectPath(ctx, trackX, trackY, fillW, 8, 4);
        ctx.fillStyle = idx === 0 ? T.accent : T.chartBar;
        ctx.fill();

        wy += 64;
        if (idx === 0 && w.active_files && w.active_files.length) {
          ctx.fillStyle = T.faint;
          ctx.font = "500 14px " + FONT_MONO;
          ctx.fillText(fitText(ctx, "↳ 活跃文件：" + w.active_files[0], CW - 116), PAD + 78, wy - 12);
          wy += 34;
        }
      });
      y += writersH;
    }

    // 6. Card: 物理硬盘健康档案
    if (disks.length) {
      y += gap;
      drawCard(ctx, T, PAD, y, CW, disksH, 24, T.cardBorder, T.cardBg);

      const secNumD = em ? (writers.length ? "04" : "03") : (writers.length ? "03" : "02");
      ctx.fillStyle = T.accent;
      ctx.font = "700 17px " + FONT_SANS;
      const diskCountTag = allDisksCount > disks.length
        ? "（展示 " + disks.length + " / 共 " + allDisksCount + " 块）"
        : "（共 " + allDisksCount + " 块）";
      ctx.fillText(secNumD + "  物理硬盘健康档案" + diskCountTag, PAD + 32, y + 26);

      let dy = y + 68;
      disks.forEach((d) => {
        roundRectPath(ctx, PAD + 32, dy, CW - 64, 136, 16);
        ctx.fillStyle = T.cardBgAlt;
        ctx.fill();
        ctx.strokeStyle = T.cardBorder;
        ctx.lineWidth = 1;
        ctx.stroke();

        const sr = String((d && d.skip_reason) || "");
        const hl = String((d && d.health_headline) || "");
        let degLabel = "基础只读";
        let degLvl = "unknown";
        if (!d.available) {
          if (sr === "breaker_timeout" || hl.includes("自动熔断")) { degLabel = "探测已熔断"; degLvl = "warn"; }
          else if (sr === "excluded" || hl.includes("手动排除")) { degLabel = "已排除 SMART"; }
          else if (sr === "usb_skipped" || hl.includes("避让 SMART")) { degLabel = "USB 已避让"; }
          else if (sr === "standby" || hl.includes("休眠")) { degLabel = "休眠跳过"; }
          else if (sr === "breaker_unsupported" || sr === "unsupported" || hl.includes("不支持")) { degLabel = "不支持透传"; }
        }
        const dc = statusColors(T, d.available ? d.health_level : degLvl);
        const statusWord = d.available ? (LEVEL_TEXT[d.health_level] || LEVEL_TEXT.unknown) : degLabel;
        const capStr = d.capacity_bytes > 0 ? fmtBytesHuman(d.capacity_bytes) : "";

        // 左侧竖色条
        roundRectPath(ctx, PAD + 32, dy + 16, 5, 104, 3);
        ctx.fillStyle = dc.fg;
        ctx.fill();

        ctx.fillStyle = T.text;
        ctx.font = "700 22px " + FONT_MONO;
        ctx.fillText(d.device, PAD + 54, dy + 18);

        const devW = ctx.measureText(d.device).width;
        ctx.font = "600 15px " + FONT_SANS;
        const stW = ctx.measureText(statusWord).width + 26;
        drawPill(ctx, PAD + CW - 52 - stW, dy + 15, statusWord, dc.fg, dc.bg, 15);

        const rawKindTag = (d.kind || "Disk") + (capStr ? " · " + capStr : "") + (d.system_role ? " · " + d.system_role : "");
        const maxKindW = Math.max(80, (PAD + CW - 52 - stW) - (PAD + 66 + devW) - 36);
        ctx.font = "600 14px " + FONT_SANS;
        const kindTag = fitText(ctx, rawKindTag, maxKindW);
        drawPill(ctx, PAD + 66 + devW, dy + 15, kindTag, T.muted, T.barTrack, 14);

        // 型号 + 评估摘要
        ctx.fillStyle = T.muted;
        ctx.font = "500 16px " + FONT_SANS;
        const showDiskSummary = Boolean(d.lifespan_summary && (report.show_lifespan_estimate || !isSsdLifespanEstSummary(d)));
        const line2 = (d.model || "未报告型号") + (showDiskSummary ? "  ·  " + d.lifespan_summary : "");
        ctx.fillText(fitText(ctx, line2, CW - 110), PAD + 54, dy + 56);

        // 底部 3 项关键数据
        const tempStr = diskTemperatureLabel(d, false);
        const ageStr = d.available && Number.isFinite(d.power_on_hours)
          ? fmtHoursAge(d.power_on_hours) + (d.power_on_hours >= 24 ? " (" + d.power_on_hours.toLocaleString("en-US") + " 小时)" : "")
          : "—";
        const isSSD = /nvme|ssd/i.test(d.kind || "");
        let thirdStr = d.health_headline || "基础只读";
        if (d.available && d.used_percent != null) {
          const rem = Math.max(0, 100 - d.used_percent);
          thirdStr = "余 " + rem + "% 寿命" + (d.total_written_bytes > 0 ? " · 累计 " + fmtBytesHuman(d.total_written_bytes) : "");
        } else if (d.available && isSSD) {
          thirdStr = d.total_written_bytes > 0 ? "累计写入 " + fmtBytesHuman(d.total_written_bytes) : (d.health_headline || "SMART 健康数据不足");
        } else if (d.available) {
          thirdStr = diskErrorLabel(d) + (d.start_stop_count > 0 ? " · 启停 " + d.start_stop_count + " 次" : "");
        }
        if (d.available && isSSD) thirdStr = diskErrorLabel(d) + " · " + thirdStr;

        ctx.fillStyle = T.faint;
        ctx.font = "600 15px " + FONT_SANS;
        const prefix = "温度 " + tempStr + "   |   通电 " + ageStr + "   |   ";
        const maxThirdW = Math.max(180, (CW - 108) - ctx.measureText(prefix).width);
        ctx.fillText(prefix + fitText(ctx, thirdStr, maxThirdW), PAD + 54, dy + 94);

        dy += 150;
      });
      y += disksH;
    }

    // 7. 精装页脚与免责声明
    y += gap;
    const fCenter = W / 2;
    ctx.strokeStyle = T.divider;
    ctx.lineWidth = 1.2;
    ctx.beginPath();
    ctx.moveTo(PAD, y + 18);
    ctx.lineTo(fCenter - 28, y + 18);
    ctx.moveTo(fCenter + 28, y + 18);
    ctx.lineTo(W - PAD, y + 18);
    ctx.stroke();

    // 中心菱形印记
    ctx.save();
    ctx.translate(fCenter, y + 18);
    ctx.rotate(Math.PI / 4);
    ctx.fillStyle = T.accent;
    ctx.fillRect(-5, -5, 10, 10);
    ctx.restore();

    ctx.textAlign = "center";
    ctx.fillStyle = T.accent;
    ctx.font = "600 16px " + FONT_SANS;
    ctx.fillText(fitText(ctx, "✓ " + (report.sanitized_notice || "已自动脱敏：隐去 IP/IPv6、MAC、账号路径与磁盘序列号"), CW), fCenter, y + 48, CW);

    ctx.fillStyle = T.faint;
    ctx.font = "500 15px " + FONT_SANS;
    ctx.fillText(fitText(ctx, report.disclaimer || "本报告由 NasVital 只读采集生成，仅供日常运维参考，不构成专业检测结论或厂商售后凭证。", CW), fCenter, y + 84, CW);

    ctx.fillStyle = T.muted;
    ctx.font = "700 17px " + FONT_MONO;
    ctx.fillText(fitText(ctx, "NasVital " + fmtVersionTag(report.version) + "  ·  github.com/songdone/NasVital", CW), fCenter, y + 126, CW);
    ctx.textAlign = "left";
  }

  global.NasVitalReport = {
    buildMarkdown,
    renderPoster,
    fmtBytesHuman,
    fmtBpsHuman,
    fmtDaysHuman,
    fmtHoursAge,
  };
})(window);
