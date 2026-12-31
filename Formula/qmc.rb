class Qmc < Formula
  desc "量子密信命令行工具：定时签到 + Telegram 通知"
  homepage "https://github.com/yv927mt6t6-code/qmc-cli"
  version "1.9.2"
  license "MIT"

  # 按平台和架构选产物：六个平台的二进制在 Release 里各有一个 tar.gz。
  # Homebrew 的 OS 模块只有 mac?/linux?，Windows 用 RUBY_PLATFORM 判断。
  windows = RUBY_PLATFORM.include?("mswin") || RUBY_PLATFORM.include?("mingw")

  if OS.mac?
    if Hardware::CPU.arm?
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-darwin-arm64.tar.gz"
      sha256 "7c81a69d5f189871c5a4b94ef186d00f2c45b412e17bb25d8b672d87818cfda3"
    else
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-darwin-amd64.tar.gz"
      sha256 "fedc77b103a6933d52d1ce073f55c6c23df4c56353d5d45af32089624098bde8"
    end
  elsif OS.linux?
    if Hardware::CPU.arm?
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-linux-arm64.tar.gz"
      sha256 "1df1408c577e22a37629f6ae0c76f6511e5b51f1ec90312aea0f15488cae2f0a"
    else
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-linux-amd64.tar.gz"
      sha256 "3c26fc28be7a6cee6a7e9a403984d8ec541c80458142a46a0fd4e2ae257e4ac2"
    end
  elsif windows
    if Hardware::CPU.arm?
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-windows-arm64.exe.tar.gz"
      sha256 "4445e809a62ea9cb357d34c0ab9b0af46795849ac288c1bb73010ecd2d5f63f9"
    else
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-windows-amd64.exe.tar.gz"
      sha256 "d9591a7726886b7559a87b247f2d6dc5e2f83ea9963e363e461a35f3c941ffa0"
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
