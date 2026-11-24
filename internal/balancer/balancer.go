// Package balancer 对应 Python 端 app/services/balancer.py。
//
// 唯一实现在 full.go：SelectRule 选规则，SelectKeyForProvider 选 key，
// rotation_states 轮询计数由 rotationIndex 内存缓存 + 5s 节流刷盘承担。
package balancer
