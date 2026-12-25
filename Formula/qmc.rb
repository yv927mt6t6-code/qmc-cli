class Qmc < Formula
  desc "量子密信命令行工具：定时签到 + Telegram 通知"
  homepage "https://github.com/yv927mt6t6-code/qmc-cli"
  version "1.7.0"
  license "MIT"

  # 按平台和架构选产物：六个平台的二进制在 Release 里各有一个 tar.gz。
  # Homebrew 的 OS 模块只有 mac?/linux?，Windows 用 RUBY_PLATFORM 判断。
  windows = RUBY_PLATFORM.include?("mswin") || RUBY_PLATFORM.include?("mingw")

  if OS.mac?
    if Hardware::CPU.arm?
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-darwin-arm64.tar.gz"
      sha256 "2becc1a28a98e501d60de0e4f2d722fe9829bf7a7e2301d6084355332c02117a"
    else
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-darwin-amd64.tar.gz"
      sha256 "08b5232ec8452963ed2b2c0c17bdc7f9ba2944715bdd76ab8dd9c5d3349038a1"
    end
  elsif OS.linux?
    if Hardware::CPU.arm?
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-linux-arm64.tar.gz"
      sha256 "1e39ef8fd173f111712183ee11a62ba054b7e85c8e03720c8d5fb5af971e85bc"
    else
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-linux-amd64.tar.gz"
      sha256 "a04de9778d91fd2c157226ac7e82d85032def1101f191166b019c6a0eff63ac8"
    end
  elsif windows
    if Hardware::CPU.arm?
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-windows-arm64.exe.tar.gz"
      sha256 "dd8024e8e37d9db3568399bc72e6d25b46a81d815f9569f9bbd0b3b70cf015a1"
    else
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-windows-amd64.exe.tar.gz"
      sha256 "3c947bf09b0def60ea0876d35469dbc11d9c7607570750e708152e099276f397"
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
