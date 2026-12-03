package emmc

import (
	"strconv"
	"strings"
)

// FlashRef 描述公开芯片数据手册中已知 eMMC 型号的颗粒工艺参考信息。
// 硬件寄存器（JEDEC CID / EXT_CSD）本身并不上报物理 NAND 颗粒类型（SLC/MLC/TLC/QLC），
// 因此此处严格标明为“型号手册参考”，未命中时返回 nil，绝不臆测。
type FlashRef struct {
	NANDType             string `json:"nand_type"`                       // "TLC" | "MLC" | "SLC" | "pSLC"
	PartNumber           string `json:"part_number,omitempty"`           // 芯片厂完整料号，如 KLMBG2JETD-B041
	FlashSpec            string `json:"flash_spec,omitempty"`            // 工艺简述，如 Samsung 3-bit V-NAND (TLC)
	RecommendedEndurance int    `json:"recommended_endurance,omitempty"` // 主机等效耐写参考倍数（已计入典型写放大 WAF）
	SourceNote           string `json:"source_note"`                     // 固定来源说明
}

// manfidTable 依据 JEDEC MMC CID MID 标准（对照 Linux mmc-utils/lsmmc.c database_mmc 及公开芯片手册），
// 以无符号整数键存储厂商 ID，彻底规避 Linux sysfs 6 位（0x000015）与 8 位（0x00000015）或简写（0x15）格式差异。
var manfidTable = map[uint32]string{
	0x02: "Kingston",
	0x11: "Toshiba / Kioxia",
	0x13: "Micron",
	0x15: "Samsung",
	0x2c: "Kingston",
	0x37: "KingMax",
	0x45: "SanDisk / Western Digital",
	0x70: "Kingston",
	0x88: "FORESEE / Longsys",
	0x89: "Intel",
	0x90: "SK Hynix",
	0x9b: "YMTC",
	0xc8: "GigaDevice",
	0xd6: "FORESEE / Longsys",
	0xf4: "BIWIN",
	0xfe: "Micron",
}

// ParseManfid 将 sysfs manfid（如 "0x000015"、"0x15"、"15"）解析为整数 ID。
func ParseManfid(raw string) (uint32, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	s = strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}

// LookupManufacturer 按整数 MID 查表返回标准化厂商名称，未知 ID 返回空字符串。
func LookupManufacturer(raw string) string {
	id, ok := ParseManfid(raw)
	if !ok {
		return ""
	}
	return manfidTable[id]
}

type flashCatalogEntry struct {
	Manfid               uint32 // 0 表示仅按唯一 PNM 匹配（如桥接字符串中提取）
	PNM                  string // 大小写不敏感匹配 CID PNM
	NANDType             string
	PartNumber           string
	FlashSpec            string
	RecommendedEndurance int
}

// knownEMMCFlashCatalog 仅收录经公开芯片数据手册确认、且在 NAS/嵌入式主机中高频出现的 eMMC PNM。
// 原则：严格按官方手册标明 MLC/TLC，未收录型号返回 nil（不臆测）。
// RecommendedEndurance 为已折算 NAS 小文件写放大（WAF ≈ 2.5~3×）的主机侧等效可写倍数：
//   - 消费级 2-bit MLC（裸颗粒约 3000 P/E，折算 WAF 后主机侧约 1000×；Z4Pro 真机 BJTD4R 实测 19.98 TB 对应 70%~80% 印证约 850×~913×）
//   - 消费级平面/早期 TLC（裸颗粒约 1500 P/E，折算 WAF 后主机侧约 500×）
var knownEMMCFlashCatalog = []flashCatalogEntry{
	// Samsung 2-bit MLC eMMC 5.0/5.1（极空间 Z4Pro / Z423 / Z2Pro / Z4S 等主流板载方案）
	{Manfid: 0x15, PNM: "BJTD4R", NANDType: "MLC", PartNumber: "KLMBG2JETD-B041", FlashSpec: "Samsung 2-bit MLC", RecommendedEndurance: 1000},
	{Manfid: 0x15, PNM: "AJTD4R", NANDType: "MLC", PartNumber: "KLMAG1JETD-B041", FlashSpec: "Samsung 2-bit MLC", RecommendedEndurance: 1000},
	{Manfid: 0x15, PNM: "CKTM4R", NANDType: "MLC", PartNumber: "KLMCG2KETM-B041", FlashSpec: "Samsung 2-bit MLC", RecommendedEndurance: 1000},
	{Manfid: 0x15, PNM: "DJNB4R", NANDType: "MLC", PartNumber: "KLMDG8JENB-B041", FlashSpec: "Samsung 2-bit MLC", RecommendedEndurance: 1000},
	{Manfid: 0x15, PNM: "BGND3R", NANDType: "MLC", PartNumber: "KLMBG4GEND-B031", FlashSpec: "Samsung 2-bit MLC", RecommendedEndurance: 1000},
	{Manfid: 0x15, PNM: "CGND3R", NANDType: "MLC", PartNumber: "KLMCG8GEND-B031", FlashSpec: "Samsung 2-bit MLC", RecommendedEndurance: 1000},
	{Manfid: 0x15, PNM: "AGND3R", NANDType: "MLC", PartNumber: "KLMAG2GEND-B031", FlashSpec: "Samsung 2-bit MLC", RecommendedEndurance: 1000},

	// SK Hynix 1x-nm 2-bit MLC eMMC 5.1
	{Manfid: 0x90, PNM: "HAG4a2", NANDType: "MLC", PartNumber: "H26M52208FPR", FlashSpec: "SK Hynix 2-bit MLC", RecommendedEndurance: 1000},
	{Manfid: 0x90, PNM: "HBG4a2", NANDType: "MLC", PartNumber: "H26M64208EMR", FlashSpec: "SK Hynix 2-bit MLC", RecommendedEndurance: 1000},
	{Manfid: 0x90, PNM: "HCG8a4", NANDType: "MLC", PartNumber: "H26M78208CMR", FlashSpec: "SK Hynix 2-bit MLC", RecommendedEndurance: 1000},

	// SanDisk / Western Digital iNAND 7250 (X2 2-bit MLC) & iNAND 7232 (TLC)
	{Manfid: 0x45, PNM: "DG4016", NANDType: "MLC", PartNumber: "SDINBDG4-16G", FlashSpec: "SanDisk iNAND 7250 X2 MLC", RecommendedEndurance: 1000},
	{Manfid: 0x45, PNM: "DG4032", NANDType: "MLC", PartNumber: "SDINBDG4-32G", FlashSpec: "SanDisk iNAND 7250 X2 MLC", RecommendedEndurance: 1000},
	{Manfid: 0x45, PNM: "DG4064", NANDType: "MLC", PartNumber: "SDINBDG4-64G", FlashSpec: "SanDisk iNAND 7250 X2 MLC", RecommendedEndurance: 1000},
	{Manfid: 0x45, PNM: "DF4016", NANDType: "TLC", PartNumber: "SDINADF4-16G", FlashSpec: "SanDisk iNAND 7232 TLC", RecommendedEndurance: 500},
	{Manfid: 0x45, PNM: "DF4032", NANDType: "TLC", PartNumber: "SDINADF4-32G", FlashSpec: "SanDisk iNAND 7232 TLC", RecommendedEndurance: 500},
	{Manfid: 0x45, PNM: "DF4064", NANDType: "TLC", PartNumber: "SDINADF4-64G", FlashSpec: "SanDisk iNAND 7232 TLC", RecommendedEndurance: 500},

	// Micron 2-bit MLC eMMC 5.0/5.1（含 L05B 工业/车规系列）
	{Manfid: 0x13, PNM: "Q2J55L", NANDType: "MLC", PartNumber: "MTFC8GAKAJCN", FlashSpec: "Micron 2-bit MLC", RecommendedEndurance: 1000},
	{Manfid: 0x13, PNM: "S0J35A", NANDType: "MLC", PartNumber: "MTFC8GAMALGT", FlashSpec: "Micron 2-bit MLC", RecommendedEndurance: 1000},
	{Manfid: 0x13, PNM: "S0J56X", NANDType: "MLC", PartNumber: "MTFC16GAPALBH", FlashSpec: "Micron 2-bit MLC", RecommendedEndurance: 1000},
	{Manfid: 0x13, PNM: "S0J57X", NANDType: "MLC", PartNumber: "MTFC32GAPALBH", FlashSpec: "Micron 2-bit MLC", RecommendedEndurance: 1000},
	{Manfid: 0xfe, PNM: "S0J56X", NANDType: "MLC", PartNumber: "MTFC16GAPALBH", FlashSpec: "Micron 2-bit MLC", RecommendedEndurance: 1000},
	{Manfid: 0xfe, PNM: "S0J57X", NANDType: "MLC", PartNumber: "MTFC32GAPALBH", FlashSpec: "Micron 2-bit MLC", RecommendedEndurance: 1000},
}

// LookupFlashRef 根据厂商 ID（可选）与设备型号/PNM 字符串匹配公开芯片手册参考。
// 支持原生 CID PNM（如 "BJTD4R"）与桥接型号字符串（如 "BAYHUB Samsung-BJTD4R-0x0003-32GB"）。
func LookupFlashRef(manfidRaw, mfrName, model string) *FlashRef {
	upModel := strings.ToUpper(strings.TrimSpace(model))
	if upModel == "" {
		return nil
	}
	parsedID, hasID := ParseManfid(manfidRaw)
	lowMfr := strings.ToLower(strings.TrimSpace(mfrName))

	for _, e := range knownEMMCFlashCatalog {
		upPNM := strings.ToUpper(e.PNM)
		if upModel != upPNM && !containsToken(upModel, upPNM) {
			continue
		}
		// 若硬件上报了 manfid，必须与条目厂商一致，杜绝跨厂误匹配
		if hasID && e.Manfid != 0 && parsedID != e.Manfid {
			continue
		}
		// 若无 manfid（例如桥接型号字符串），当提供了厂商名时做温和交叉校验
		if !hasID && lowMfr != "" && e.Manfid != 0 {
			expectedMfr := strings.ToLower(manfidTable[e.Manfid])
			if expectedMfr != "" && !strings.Contains(expectedMfr, lowMfr) && !strings.Contains(lowMfr, strings.Split(expectedMfr, " ")[0]) {
				// 桥接厂商名可能是 "BayHub"，此时允许靠模型串里的具体厂名或 PNM 放行
				if !strings.Contains(lowMfr, "bayhub") {
					continue
				}
			}
		}
		return &FlashRef{
			NANDType:             e.NANDType,
			PartNumber:           e.PartNumber,
			FlashSpec:            e.FlashSpec,
			RecommendedEndurance: e.RecommendedEndurance,
			SourceNote:           "按公开芯片手册型号匹配（仅供参考，硬件寄存器不直接上报颗粒）",
		}
	}
	return nil
}

// containsToken 检查 token 是否作为独立分段出现在 model 中（用非字母数字分隔，如 "BAYHUB Samsung-BJTD4R-0x0003-32GB"）。
func containsToken(model, token string) bool {
	if len(token) < 5 {
		return false
	}
	idx := strings.Index(model, token)
	if idx < 0 {
		return false
	}
	leftOK := idx == 0 || !isAlphaNum(model[idx-1])
	end := idx + len(token)
	rightOK := end == len(model) || !isAlphaNum(model[end])
	return leftOK && rightOK
}

func isAlphaNum(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}
