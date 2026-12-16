package run

import "time"

// ErrorThrottler 错误节流器。
//
// 在进行轮询操作时，每次查询都可能因为网络波动暂时无法获取数据，
// 也可能因为配置失效，永久无法获取数据。为了减少偶发性错误产生日志，
// 需要在一个时间窗口内累计产生一定量的错误才视为真的发生了错误，需要打印日志。
// 如果因为配置失效，每次轮询都产生错误，也会频繁的产生日志，因此设置了冷却时间，
// 每次产生日志后一段时间内不再响应错误。
type ErrorThrottler struct {
	Threshold int           // 响应阈值
	Window    time.Duration // 时间窗口
	Cooldown  time.Duration // 冷却时间

	timestamps []time.Time // 产生错误时的时间，每次记录错误时会清理窗口外的时间戳
	lastPrint  time.Time   // 上次响应错误的时间
}

// Record 记录错误，返回 true 表示需要打印日志
func (et *ErrorThrottler) Record() bool {
	// 清理窗口外的时间戳并添加当前错误
	i := 0
	now := time.Now()
	cutoff := now.Add(-et.Window)
	for ; i < len(et.timestamps); i++ {
		if et.timestamps[i].After(cutoff) {
			break
		}
	}
	et.timestamps = append(et.timestamps[i:], now)

	// 检查是否达到阈值并满足冷却条件
	if len(et.timestamps) >= et.Threshold && now.Sub(et.lastPrint) > et.Cooldown {
		et.lastPrint = now
		return true
	}
	return false
}
