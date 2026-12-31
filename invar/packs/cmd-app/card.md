# gobase/cmd-app

将 binary 设为命令名，使用小写字母开头，可含数字和短横线。常驻模式生成由 app 管理的业务组件，默认只提供探针。一次性模式输出一条消息。在 work.go 中接入业务，在 main_test.go 中补充断言。入口不设置进程全局日志器。可查阅 gobase/app 的 lifecycle 指南。
