package health

import (
	"fmt"
	"math"

	"vpanel/internal/rpc"
)

// TrafficRecent is how many minutes the traffic checks look at.
const TrafficRecent = 5

// Thresholds of the traffic checks, over TrafficRecent minutes.
const (
	spikeMinRPM  = 300  // requests per minute before a rise counts
	spikeFactor  = 5    // times the usual rate
	oneIPMinReq  = 1500 // requests from the busiest address
	oneIPShare   = 0.5  // of the website's requests
	errorsMinReq = 200
	errorsShare  = 0.2 // 5xx answers
)

// TrafficWatch is what a website received over the last TrafficRecent
// minutes. Baseline is its usual rate (requests per minute over the hour
// before), -1 while not known yet.
type TrafficWatch struct {
	Site, Domain string
	Req, S5      int
	TopIP        string
	TopIPReq     int
	TopProxied   bool // the busiest address came through Cloudflare
	Baseline     float64
}

// trafficChecks returns a check for each website with a problem, or one
// "all normal" check when none has.
func trafficChecks(list []TrafficWatch) []rpc.HealthCheck {
	var out []rpc.HealthCheck
	for _, t := range list {
		if c, ok := trafficCheck(t); ok {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		out = append(out, rpc.HealthCheck{Key: "traffic", Group: "web", Where: "Lưu lượng website", Level: OK,
			Title: "Không website nào bị dồn truy cập bất thường", Link: "/health/traffic"})
	}
	return out
}

func trafficCheck(t TrafficWatch) (rpc.HealthCheck, bool) {
	where := t.Domain
	if where == "" {
		where = t.Site
	}
	c := rpc.HealthCheck{Key: "traffic:" + t.Site, Group: "web", Where: "Website " + where, Level: Warn,
		Link: "/health/traffic?site=" + t.Site}
	rpm := float64(t.Req) / TrafficRecent
	switch {
	case t.TopIPReq >= oneIPMinReq && float64(t.TopIPReq) >= oneIPShare*float64(t.Req):
		c.Title = "Một địa chỉ IP gửi phần lớn truy cập"
		c.Value = fmt.Sprintf("%s gửi %d/%d request (%d%%) trong %d phút", t.TopIP, t.TopIPReq, t.Req,
			int(math.Round(100*float64(t.TopIPReq)/float64(t.Req))), TrafficRecent)
		c.Detail = "Một máy gửi dồn dập vào website: thường là bot cào dữ liệu, công cụ dò lỗi hoặc tấn công làm quá tải, đôi khi là dịch vụ của chính bạn gọi API liên tục."
		c.Hint = "Mở Giám sát → Lưu lượng để xem nó gọi những đường dẫn nào. Không phải của bạn thì chặn IP đó ngay tại bảng."
		if t.TopProxied {
			c.Hint = "Địa chỉ này đi qua Cloudflare: chặn ở tường lửa VPS không có tác dụng, hãy chặn trong Cloudflare (Security → WAF) hoặc bật Under Attack Mode."
		}
	case rpm >= spikeMinRPM && t.Baseline >= 0 && rpm >= spikeFactor*math.Max(t.Baseline, 1):
		c.Title = "Lưu lượng tăng đột biến"
		c.Value = fmt.Sprintf("%.0f request/phút, thường khoảng %.0f", rpm, t.Baseline)
		c.Detail = "Website nhận nhiều request hơn hẳn mức của một giờ qua, từ nhiều địa chỉ. Có thể là lượng khách thật tăng (quảng cáo, bài viết được chia sẻ) hoặc tấn công từ nhiều máy (DDoS)."
		c.Hint = "Xem Giám sát → Lưu lượng: các địa chỉ, đường dẫn và trình duyệt gửi nhiều nhất. Nếu là tấn công từ rất nhiều máy, nên đưa website qua Cloudflare."
	case t.Req >= errorsMinReq && float64(t.S5) >= errorsShare*float64(t.Req):
		c.Title = "Website trả lỗi 5xx nhiều"
		c.Value = fmt.Sprintf("%d/%d request lỗi (%d%%) trong %d phút", t.S5, t.Req, int(math.Round(100*float64(t.S5)/float64(t.Req))), TrafficRecent)
		c.Detail = "Lỗi 502/503/504 thường là project hoặc PHP phía sau đã dừng, quá tải hoặc trả lời quá chậm; 500 là lỗi trong code."
		c.Hint = "Xem trạng thái và nhật ký của project hoặc PHP của website, và mức RAM/CPU của nó ở Giám sát → Lưu lượng."
	default:
		return c, false
	}
	return c, true
}
