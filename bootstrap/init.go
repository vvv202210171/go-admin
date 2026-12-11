package bootstrap

import (
	"context"
	"fmt"
	"go-admin/app/controllers/tinode"
	"go-admin/app/global/app"
	"go-admin/app/global/consts"
	"go-admin/app/models"
	"go-admin/app/scheduler"
	"go-admin/app/service"
	"go-admin/app/utils/cachehelper"
	"go-admin/app/utils/casbinhelper"
	"go-admin/app/utils/gormhelper"
	"go-admin/app/utils/response"
	"go-admin/app/utils/schedulerhelper"
	"go-admin/app/utils/sysconfighelper"
	"go-admin/app/utils/tokenhelper"
	"go-admin/app/utils/uploadhelper"
	"go-admin/app/utils/ymlconfig"
	"log"
	"os"
	"strings"
	"time"

	"go-admin/app/global/myerrors"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"

	"gorm.io/gorm"
)

// init 初始化后台服务、数据库及账号验证器存储。
// 修改时间：2026-12-11 13:39 +08:00
func init() {
	// 检查必要的文件夹是否存在，且加载配置文件
	checkRequiredFoldersAndConfig()
	// 加载版本信息
	if err := app.LoadVersionInfo(); err != nil {
		log.Println("加载版本信息失败", err)
	}
	// 日志
	app.ZapLog = createZapFactory(service.ZapLogHandler)
	// 初始化数据库
	initDB()
	// 采样当天最高在线人数。须在数据库就绪之后。
	tinode.StartOnlinePeakSampler()

	// 初始化系统配置（自动建表播种 sys_config 并加载缓存，须在数据库就绪后、业务消费前）
	initSysConfig()
	if err := models.EnsureUserGoogleCredentials(context.Background()); err != nil {
		log.Fatalf("初始化账号谷歌验证器失败: %v", err)
	}
	if err := models.EnsureMerchants(context.Background()); err != nil {
		log.Fatal("初始化商户设置失败: " + err.Error())
	}

	// 初始化超管账号（按 server.initadmin 配置，全新部署时自动创建）
	initAdmin()

	// 初始化casbin
	app.CasbinV2 = casbinhelper.NewCasbinHelper()
	err := app.CasbinV2.InitCasbin(app.DB(), app.ConfigYml.GetString("casbin.modelconfig"))
	if err != nil {
		log.Fatal("CasbinV2.InitCasbin err :" + err.Error())
	}

	//初始化缓存
	app.Cache = initCache()

	// 初始化token管理
	app.TokenManager = initTokenManager(app.Cache)

	// 初始化文件上传服务
	app.UploadService = newUploadService()

	// 初始化任务调度器
	app.JobScheduler = newScheduler()

	// 注册所有执行器
	scheduler.RegisterExecutors()

	// 从数据库加载启用的任务到调度器及任务结果处理器
	scheduler.LoadJobsFromDB()

	// 初始化Response
	app.Response = response.NewResponseHandler()
	//首次部署使用
	// initAdmin()
}

// initSysConfig 初始化系统配置（sys_config 表补种缺失配置行并加载缓存）。
// 失败直接致命退出：配置读取遍布登录/验证码/密码中间件，缺表时不应带病启动。
// sys_config 表不自动创建（遵循部署惯例），需先导入 resource/database 下的结构 SQL
func initSysConfig() {
	if err := sysconfighelper.Instance().Init(); err != nil {
		log.Fatal("初始化系统配置失败(sys_config): " + err.Error() +
			" —— 请确认已导入 resource/database 下对应数据库的结构 SQL（含 sys_config 表）")
	}
}

// newScheduler 初始化任务调度器
func newScheduler() app.JobSchedulerInterf {
	logDir := app.BasePath + app.ConfigYml.GetString("scheduler.log.dir")

	// 解析日志级别
	levelStr := app.ConfigYml.GetString("scheduler.log.level")
	var level schedulerhelper.LogLevel
	switch levelStr {
	case "debug":
		level = schedulerhelper.LevelDebug
	case "info":
		level = schedulerhelper.LevelInfo
	case "warn":
		level = schedulerhelper.LevelWarn
	case "error":
		level = schedulerhelper.LevelError
	case "fatal":
		level = schedulerhelper.LevelFatal
	default:
		level = schedulerhelper.LevelInfo
	}

	// 获取结果通道缓冲大小
	bufferSize := app.ConfigYml.GetInt("scheduler.job_results_buffer_size")
	if bufferSize <= 0 {
		bufferSize = 1000 // 默认值
	}

	scheduler := schedulerhelper.NewJobScheduler(
		schedulerhelper.WithLoggerConfig(logDir, level),
		schedulerhelper.WithJobResultsBufferSize(bufferSize),
	)

	// 启动调度器
	scheduler.Start()

	return scheduler
}

// 初始化文件上传服务
func newUploadService() app.UploadServiceInterf {
	uploadService, err := uploadhelper.CreateUploadService()
	if err != nil {
		log.Fatal("初始化文件上传服务失败: " + err.Error())
	}
	return uploadService
}

// 初始化token管理
func initTokenManager(cache app.CacheInterf) app.TokenManagerInterf {
	// token 过期时间配置约定为纯数字秒数（GetInt 解析）；勿改回 GetDuration——
	// 那会把纯数按纳秒解析、再经 tokenhelper 换算放大，"1h" 等时长写法会被放大数亿倍导致 token 永不过期
	tokenExpireSec := app.ConfigYml.GetInt("token.jwttokenexpire")
	refreshExpireSec := app.ConfigYml.GetInt("token.jwttokenrefreshexpire")
	if tokenExpireSec <= 0 || refreshExpireSec <= 0 {
		log.Fatalf("token 配置错误：jwttokenexpire=%d、jwttokenrefreshexpire=%d，必须为正整数秒数（勿写 1h/30m 等时长格式），请检查 config.yml",
			tokenExpireSec, refreshExpireSec)
	}

	return &tokenhelper.RedisTokenManager{
		Ctx:            context.Background(),
		RedisHelper:    cache,
		TokenExpire:    time.Duration(tokenExpireSec) * time.Second,
		RefreshExpire:  time.Duration(refreshExpireSec) * time.Second,
		CacheKeyPrefix: app.ConfigYml.GetString("token.cachekeyprefix"),
		IsCache:        app.ConfigYml.GetBool("token.iscache"),
	}
}

// 初始化缓存
func initCache() app.CacheInterf {
	cacheType := app.ConfigYml.GetString("server.cachetype")
	switch cacheType {
	case "redis":
		//从配置中获取 Redis 的相关配置
		redisAddr := fmt.Sprintf("%s:%d", app.ConfigYml.GetString("redis.host"), app.ConfigYml.GetInt("redis.port"))
		redisPass := app.ConfigYml.GetString("redis.password")
		redisDB := app.ConfigYml.GetInt("redis.indexdb")
		// 初始化 Redis 缓存
		redisHelper, err := cachehelper.NewRedisCache(redisAddr, redisPass, redisDB)
		if err != nil {
			log.Fatal("初始化 Redis 缓存失败: " + err.Error())
		}
		log.Println("初始化 Redis 缓存成功")
		return redisHelper
	case "memory":
		// 初始化内存缓存
		memoryHelper := cachehelper.NewMemoryHelper()
		return memoryHelper
	default:
		// 默认使用内存缓存
		memoryHelper := cachehelper.NewMemoryHelper()
		return memoryHelper
	}
}

// 初始化数据库
func initDB() {
	// mysql
	if app.ConfigYml.GetInt("gormv2.mysql.isinitglobalgormmysql") == 1 {
		if dbMysql, err := gormhelper.GetOneMysqlClient(); err != nil {
			log.Fatal(myerrors.ErrorsGormInitFail + err.Error())
		} else {
			app.GormDbMysql = dbMysql
		}
	}
	//sqlserver
	if app.ConfigYml.GetInt("gormv2.sqlserver.isinitglobalgormsqlserver") == 1 {
		if dbSqlserver, err := gormhelper.GetOneSqlserverClient(); err != nil {
			log.Fatal(myerrors.ErrorsGormInitFail + err.Error())
		} else {
			app.GormDbSqlserver = dbSqlserver
		}
	}
	//postgresql
	if app.ConfigYml.GetInt("gormv2.postgresql.isinitglobalgormpostgresql") == 1 {
		if dbPostgresql, err := gormhelper.GetOnePostgreSqlClient(); err != nil {
			log.Fatal(myerrors.ErrorsGormInitFail + err.Error())
		} else {
			app.GormDbPostgreSql = dbPostgresql
		}
	}

	// 启动期校验 usedbtype 对应的连接确实已初始化。
	// 否则该类配置错误（如 usedbtype=mysql 但 isinitglobalgormmysql=0）会被推迟到
	// 首个请求调用 app.DB() 时才 log.Fatal，表现为"启动一切正常、一来请求进程即挂"
	usedbtype := app.ConfigYml.GetString("gormv2.usedbtype")
	var activeDB *gorm.DB
	var initSwitch string
	switch usedbtype {
	case consts.DbTypeMySql:
		activeDB, initSwitch = app.GormDbMysql, "gormv2.mysql.isinitglobalgormmysql"
	case consts.DbTypeSqlServer:
		activeDB, initSwitch = app.GormDbSqlserver, "gormv2.sqlserver.isinitglobalgormsqlserver"
	case consts.DbTypePostgreSql:
		activeDB, initSwitch = app.GormDbPostgreSql, "gormv2.postgresql.isinitglobalgormpostgresql"
	default:
		log.Fatalf("数据库配置错误：gormv2.usedbtype=%q 不是有效类型（mysql/sqlserver/postgresql），请检查 config.yml", usedbtype)
	}
	if activeDB == nil {
		log.Fatalf("数据库配置错误：gormv2.usedbtype=%s，但 %s 未开启，对应连接未初始化，请检查 config.yml", usedbtype, initSwitch)
	}
}

// createZapFactory 创建zap日志工厂
func createZapFactory(entry func(zapcore.Entry) error) *zap.Logger {
	// 获取程序所处的模式：  开发调试 、 生产
	appDebug := app.ConfigYml.GetBool("server.appdebug")

	// 判断程序当前所处的模式，调试模式直接返回一个便捷的zap日志管理器地址，所有的日志打印到控制台即可
	if appDebug == true {
		if logger, err := zap.NewDevelopment(zap.Hooks(entry)); err == nil {
			return logger
		} else {
			log.Fatal("创建zap日志包失败，详情：" + err.Error())
		}
	}

	// 以下才是 非调试（生产）模式所需要的代码
	encoderConfig := zap.NewProductionEncoderConfig()

	timePrecision := app.ConfigYml.GetString("logs.timeprecision")
	var recordTimeFormat string
	switch timePrecision {
	case "second":
		recordTimeFormat = "2006-01-02 15:04:05"
	case "millisecond":
		recordTimeFormat = "2006-01-02 15:04:05.000"
	default:
		recordTimeFormat = "2006-01-02 15:04:05"

	}
	encoderConfig.EncodeTime = func(t time.Time, enc zapcore.PrimitiveArrayEncoder) {
		enc.AppendString(t.Format(recordTimeFormat))
	}
	encoderConfig.EncodeLevel = zapcore.CapitalLevelEncoder
	encoderConfig.TimeKey = "created_at" // 生成json格式日志的时间键字段，默认为 ts,修改以后方便日志导入到 ELK 服务器

	var encoder zapcore.Encoder
	switch app.ConfigYml.GetString("logs.textformat") {
	case "console":
		encoder = zapcore.NewConsoleEncoder(encoderConfig) // 普通模式
	case "json":
		encoder = zapcore.NewJSONEncoder(encoderConfig) // json格式
	default:
		encoder = zapcore.NewConsoleEncoder(encoderConfig) // 普通模式
	}
	// 写入器
	fileName := app.BasePath + app.ConfigYml.GetString("logs.zaplogname")
	lumberJackLogger := &lumberjack.Logger{
		Filename:   fileName,                                //日志文件的位置
		MaxSize:    app.ConfigYml.GetInt("logs.maxsize"),    //在进行切割之前，日志文件的最大大小（以MB为单位）
		MaxBackups: app.ConfigYml.GetInt("logs.maxbackups"), //保留旧文件的最大个数
		MaxAge:     app.ConfigYml.GetInt("logs.maxage"),     //保留旧文件的最大天数
		Compress:   app.ConfigYml.GetBool("logs.compress"),  //是否压缩/归档旧文件
	}
	writer := zapcore.AddSync(lumberJackLogger)
	// 开始初始化zap日志核心参数，
	//参数一：编码器
	//参数二：写入器
	//参数三：参数级别，debug级别支持后续调用的所有函数写日志，如果是 fatal 高级别，则级别>=fatal 才可以写日志

	// 从配置文件读取日志等级
	logLevelStr := app.ConfigYml.GetString("logs.level")
	var logLevel zapcore.Level
	switch logLevelStr {
	case "debug":
		logLevel = zap.DebugLevel
	case "info":
		logLevel = zap.InfoLevel
	case "warn":
		logLevel = zap.WarnLevel
	case "error":
		logLevel = zap.ErrorLevel
	case "fatal":
		logLevel = zap.FatalLevel
	case "panic":
		logLevel = zap.PanicLevel
	default:
		logLevel = zap.InfoLevel // 默认使用 info 级别
	}

	zapCore := zapcore.NewCore(encoder, writer, logLevel)
	return zap.New(zapCore, zap.AddCaller(), zap.Hooks(entry), zap.AddStacktrace(zap.WarnLevel))
}

func checkRequiredFoldersAndConfig() {
	path, err := os.Getwd()
	if err != nil {
		log.Fatal("获取当前工作目录失败", err)
	}
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "-test") {
		app.BasePath = strings.Replace(strings.Replace(path, `\test`, "", 1), `/test`, "", 1)
	} else {
		app.BasePath = path
	}
	log.Println("当前项目根目录:", app.BasePath)

	// 检查配置文件是否存在
	if _, err := os.Stat(app.BasePath + consts.ConfigFilePath); os.IsNotExist(err) {
		log.Fatal("配置文件夹不存在")
	}
	app.ConfigYml = ymlconfig.CreateYamlFactory(app.BasePath + "/config")
}
