package main
import "fmt"
type Limiter struct{
	active int
	limit int
}
func (l *Limiter) tryAcquire() bool {
    if l.active < l.limit{
		l.active++
		return true
	}else{
		return false
	}
}

func (l *Limiter) release() {
    l.active--
}

func (l *Limiter) available() int {
    return l.limit - l.active
}
func main() {
    reports := Limiter{limit: 3}

    fmt.Println(reports.tryAcquire())
    fmt.Println(reports.tryAcquire())
    fmt.Println(reports.tryAcquire())
    fmt.Println(reports.tryAcquire())

    reports.release()

    fmt.Println(reports.available())
    fmt.Println(reports.tryAcquire())
    fmt.Println(reports.available())
}