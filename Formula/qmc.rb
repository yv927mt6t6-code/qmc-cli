class Qmc < Formula
  desc "量子密信命令行工具：定时签到 + Telegram 通知"
  homepage "https://github.com/yv927mt6t6-code/qmc-cli"
  version "1.4.1"
  license "MIT"

  # 按平台和架构选产物：六个平台的二进制在 Release 里各有一个 tar.gz。
  # Homebrew 的 OS 模块只有 mac?/linux?，Windows 用 RUBY_PLATFORM 判断。
  windows = RUBY_PLATFORM.include?("mswin") || RUBY_PLATFORM.include?("mingw")

  if OS.mac?
    if Hardware::CPU.arm?
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-darwin-arm64.tar.gz"
      sha256 "0d8118fbccc32ab77dc218318442c7646dee5baf7444d67c23fe3ec796056e98"
    else
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-darwin-amd64.tar.gz"
      sha256 "b08d046a05d1117b7b28d1489bcbfb5c4d9d2752c99af7b6916cf12b8ea3a16e"
    end
  elsif OS.linux?
    if Hardware::CPU.arm?
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-linux-arm64.tar.gz"
      sha256 "2217333855c162716a68328d1f3a0ce78cdef9cf1c760ef93517dc7d5ba299e5"
    else
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-linux-amd64.tar.gz"
      sha256 "aeed72d0ffd59a76f7aed365dd558d840083ab193117a41341aa886ffb86db00"
    end
  elsif windows
    if Hardware::CPU.arm?
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-windows-arm64.exe.tar.gz"
      sha256 "b1a8ec0e0494184ee4bf17c76c12c97f1221366485a0bb49d4ad3e92bfa55098"
    else
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-windows-amd64.exe.tar.gz"
      sha256 "5a7cc84bbe51df2dbf7af93cf7d8d833294a25659d4eaeaaad155228d64b974e"
    end
  end

  def install
    if RUBY_PLATFORM.include?("mswin") || RUBY_PLATFORM.include?("mingw")
      bin.install "qmc.exe"
    else
      bin.install "qmc"
    end
  end

  def caveats
    <<~EOS
      Homebrew 7 起，第三方 tap 要先信任才能安装。如果上面报
      「untrusted tap」，先跑一次：

        brew trust yv927mt6t6-code/qmc

      qmc 需要一个 .env 配置文件（手机号、密码、考勤点名称）。
      程序固定读 ~/.config/qmc/.env
      （Windows 是 C:\Users\<用户>\.config\qmc\.env），
      Homebrew 的安装目录里放不了它：

        mkdir -p ~/.config/qmc
        curl -sLO https://raw.githubusercontent.com/yv927mt6t6-code/qmc-cli/main/.env.example
        mv .env.example ~/.config/qmc/.env
        chmod 600 ~/.config/qmc/.env
        $EDITOR ~/.config/qmc/.env

      登录一次拿到考勤 token，再装定时任务：

        qmc login
        qmc schedule install

      详细说明见 https://github.com/yv927mt6t6-code/qmc-cli#下载与安装
    EOS
  end
end
